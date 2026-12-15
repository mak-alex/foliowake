package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/web"
)

const (
	migrationOldHost = "192.168.50.21:7411"
	migrationNewHost = "192.168.50.37:7411"
	migrationProfile = "0123456789abcdef0123456789abcdef"
	migrationRemote  = "abcdef0123456789abcdef0123456789"
)

func migrationListener(t *testing.T, key ed25519.PrivateKey, address string, handler http.Handler) (*httptest.Server, string) {
	t.Helper()
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.ParseIP(host)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	public := key.Public().(ed25519.PublicKey)
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	pin := sha256.Sum256(parsed.RawSubjectPublicKeyInfo)
	return server, hex.EncodeToString(pin[:])
}

func migrationClient(t *testing.T, addresses map[string]string) *http.Client {
	t.Helper()
	client := lanClient()
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		target, ok := addresses[address]
		if !ok {
			return nil, errors.New("нет синтетического слушателя")
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func TestServerMigrationKeepsDeviceBooksAndPendingChanges(t *testing.T) {
	const contents = "Содержимое книги, добавленной без сети."
	secret := sha256.Sum256([]byte("Синтетический ключ устройства"))
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldServer, pin := migrationListener(t, key, migrationOldHost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	var available, wrongProfile atomic.Bool
	available.Store(true)
	var bearerRequests, uploads, syncedNotes atomic.Int32
	newServer, _ := migrationListener(t, key, migrationNewHost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("новое подключение не использовало прежний ключ устройства")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		bearerRequests.Add(1)
		if !available.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/api/v1/auth/profile":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": migrationProfile, "device": !wrongProfile.Load()})
		case "/api/v1/health":
			io.WriteString(w, `{"version":"test","ready":true,"offline_writes":true}`)
		case "/api/v1/imports/books":
			form, err := r.MultipartReader()
			if err != nil {
				t.Error(err)
				return
			}
			part, err := form.NextPart()
			if err != nil {
				t.Error(err)
				return
			}
			body, err := io.ReadAll(part)
			if err != nil || string(body) != contents || part.FileName() != "Книга.txt" {
				t.Error("новый сервер получил другой оригинал")
			}
			uploads.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []localRecord{{ID: migrationRemote, Format: "txt"}}})
		case "/api/v1/books/" + migrationRemote + "/state":
			var patch localPatch
			if json.NewDecoder(r.Body).Decode(&patch) != nil || patch.Position == nil {
				t.Error("новый сервер не получил позицию")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(localRecord{ID: migrationRemote, Format: "txt", State: recordState{Position: *patch.Position, UpdatedAt: 1}})
		case "/api/v1/books/" + migrationRemote + "/annotations":
			var note localAnnotation
			if r.Method == http.MethodPost {
				if json.NewDecoder(r.Body).Decode(&note) != nil || note.Text != "Заметка без сети" || note.BookID != migrationRemote {
					t.Error("новый сервер получил чужую заметку")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				syncedNotes.Add(1)
				note.UpdatedAt = 2
				_ = json.NewEncoder(w).Encode(note)
				return
			}
			_ = json.NewEncoder(w).Encode(annotationPage{})
		default:
			http.NotFound(w, r)
		}
	}))
	client := migrationClient(t, map[string]string{
		migrationOldHost: oldServer.Listener.Addr().String(), migrationNewHost: newServer.Listener.Addr().String(),
	})
	pair, err := parsePairing("https://"+migrationOldHost, token)
	if err != nil {
		t.Fatal(err)
	}
	pair.pin, pair.accountID, pair.device = pin, migrationProfile, true
	files := pairingFiles{dir: t.TempDir(), noBackup: t.TempDir()}
	if err := files.save(pair); err != nil {
		t.Fatal(err)
	}
	previous, err := newOfflineSession(t.Context(), pair, client, files.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(previous.close)
	input := filepath.Join(t.TempDir(), "Книга.txt")
	if err := os.WriteFile(input, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := previous.importLocal(t.Context(), input, "Книга.txt")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) {
		t.Helper()
		w := httptest.NewRecorder()
		previous.ServeHTTP(w, httptest.NewRequest(method, previous.androidOrigin()+path, strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("не удалось записать изменения офлайн: %d %s", w.Code, w.Body.String())
		}
	}
	request(http.MethodPost, "/api/v1/books/"+id+"/annotations", `{"kind":"note","text":"Заметка без сети"}`)
	request(http.MethodPatch, "/api/v1/books/"+id+"/state", `{"position":{"fraction":0.42}}`)
	configPath := filepath.Join(files.dir, "server.json")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	imposter := pair
	imposter.pin = strings.Repeat("0", 64)
	if next, err := prepareServerMigration(t.Context(), t.Context(), client, imposter, migrationNewHost); next != nil || !errors.Is(err, errServerKeyChanged) || bearerRequests.Load() != 0 {
		t.Fatalf("изменившийся ключ допустил проверку Bearer: %v", err)
	}
	wrongProfile.Store(true)
	if next, err := prepareServerMigration(t.Context(), t.Context(), client, pair, migrationNewHost); next != nil || err == nil || uploads.Load() != 0 {
		t.Fatal("профиль другого типа получил данные прежнего устройства")
	}
	wrongProfile.Store(false)
	next, err := prepareServerMigration(t.Context(), t.Context(), client, pair, migrationNewHost)
	if err != nil {
		t.Fatal(err)
	}
	previous.close()
	noSecret := pairingFiles{dir: files.dir}
	if session, err := noSecret.commitSession(next); session != nil || err == nil || uploads.Load() != 0 {
		t.Fatal("неудачное сохранение переключило синхронизацию")
	}
	stillSaved, err := os.ReadFile(configPath)
	if err != nil || !bytes.Equal(stillSaved, before) {
		t.Fatal("отклонённый перенос изменил сохранённое подключение")
	}

	next, err = prepareServerMigration(t.Context(), t.Context(), client, pair, migrationNewHost)
	if err != nil {
		t.Fatal(err)
	}
	available.Store(false)
	after, err := files.commitSession(next)
	if err != nil {
		t.Fatal(err)
	}
	after.close()
	reopenedPair, err := files.load()
	if err != nil || reopenedPair.origin.String() != "https://"+migrationNewHost ||
		reopenedPair.storageOrigin() != "https://"+migrationOldHost || reopenedPair.token != token {
		t.Fatalf("повторный запуск не сохранил новое подключение: %v", err)
	}
	reopened, err := newOfflineSession(t.Context(), reopenedPair, client, files.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	item, ok := reopened.local.get(id)
	if !ok || reopened.local.profileKey != previous.local.profileKey || item.ImportTarget != previous.local.profileKey ||
		item.Record.State.Position.Fraction != .42 || len(item.NoteChanges) != 1 {
		t.Fatal("при переносе потерялись офлайн-книга, позиция или очередь заметок")
	}
	if raw, err := os.ReadFile(reopened.local.localPath(item)); err != nil || string(raw) != contents {
		t.Fatalf("оригинал офлайн-книги недоступен: %v", err)
	}
	available.Store(true)
	reopened.syncOffline()
	if uploads.Load() != 1 || syncedNotes.Load() != 1 {
		t.Fatalf("новый сервер не принял очередь: книг %d, заметок %d", uploads.Load(), syncedNotes.Load())
	}
}

func TestServerMigrationForLegacyOwnerProvesNewAddressBeforeBearer(t *testing.T) {
	secret := sha256.Sum256([]byte("Синтетический ключ владельца"))
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	anonymous := atomic.Int32{}
	authorized := atomic.Int32{}
	encodedPublicKey, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	spki := sha256.Sum256(encodedPublicKey)
	server, pin := migrationListener(t, key, migrationNewHost, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == web.MobileOwnerProofPath {
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.TLS == nil {
				t.Error("непроверенный адрес получил секрет")
			}
			nonce, valid := web.DecodeMobileOwnerProofValue(r.URL.Query().Get("nonce"))
			if !valid {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			anonymous.Add(1)
			proof := web.MobileOwnerProof(secret, nonce, spki)
			io.WriteString(w, base64.RawURLEncoding.EncodeToString(proof[:]))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("владелец не передал ключ после подтверждения")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authorized.Add(1)
		switch r.URL.Path {
		case "/api/v1/auth/profile":
			io.WriteString(w, `{"id":"owner"}`)
		case "/api/v1/health":
			io.WriteString(w, `{"version":"test","ready":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	client := migrationClient(t, map[string]string{migrationNewHost: server.Listener.Addr().String()})
	old, err := parsePairing("http://192.168.50.21:7410", token)
	if err != nil {
		t.Fatal(err)
	}
	incorrect := old
	incorrect.token = strings.Repeat("A", 43)
	if next, err := prepareServerMigration(t.Context(), t.Context(), client, incorrect, migrationNewHost); next != nil || !errors.Is(err, errMigrationOwnerProof) || authorized.Load() != 0 {
		t.Fatal("неподтверждённый адрес получил доступ владельца")
	}
	next, err := prepareServerMigration(t.Context(), t.Context(), client, old, migrationNewHost)
	if err != nil {
		t.Fatal(err)
	}
	defer next.close()
	if next.pair.pin != pin || next.pair.storageOrigin() != old.origin.String() || anonymous.Load() != 2 || authorized.Load() != 2 {
		t.Fatal("перенос владельца не сохранил прежний каталог после проверки")
	}
}

func TestServerMigrationReportsHTTPPortAndUnavailableAddress(t *testing.T) {
	const httpEndpoint = "192.168.50.37:7410"
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("HTTP endpoint received an application request")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer plain.Close()
	client := migrationClient(t, map[string]string{httpEndpoint: plain.Listener.Addr().String()})
	old, err := parsePairing("http://192.168.50.21:7410", strings.Repeat("A", 43))
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := parsePairing("https://"+migrationOldHost, old.token)
	if err != nil {
		t.Fatal(err)
	}
	pinned.pin = strings.Repeat("0", 64)
	messages := serverMigrationText("en")
	for _, tc := range []struct {
		name, address, message string
		previous               pairing
	}{
		{"legacy owner, HTTP port", httpEndpoint, "This port serves HTTP. Use the HTTPS address from your server settings.", old},
		{"legacy owner, unreachable", migrationNewHost, messages.unavailable, old},
		{"pinned profile, HTTP port", httpEndpoint, messages.httpPort, pinned},
		{"pinned profile, unreachable", migrationNewHost, messages.unavailable, pinned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, err := prepareServerMigration(t.Context(), t.Context(), client, tc.previous, tc.address)
			if next != nil || err == nil || messages.connectionError(err) != tc.message {
				t.Errorf("expected %q, got %q", tc.message, messages.connectionError(err))
			}
		})
	}
}
