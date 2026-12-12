package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"libreshelf/service"
	"libreshelf/source"
)

func TestSharedINPXStatusAndDownloadRemainOwnerOnly(t *testing.T) {
	ctx := t.Context()
	data, collection := t.TempDir(), filepath.Join(t.TempDir(), "books")
	if err := os.Mkdir(collection, 0700); err != nil {
		t.Fatal(err)
	}
	app, err := service.New(ctx, service.Options{DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := os.WriteFile(filepath.Join(collection, "Первая книга.txt"), []byte("Проверочная книга."), 0600); err != nil {
		t.Fatal(err)
	}
	def, err := app.SaveSource(source.Definition{Path: collection, Kind: "files", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("обход источника: %+v %v", done, err)
	}
	path := "/api/v1/sources/" + def.ID + "/inpx"
	handler := NewLoopback(app)
	read := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:7410"+path, nil)
		req.RemoteAddr = "127.0.0.1:55101"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		return out
	}
	status := func() []service.INPXStatus {
		t.Helper()
		response := read(path, "")
		var payload struct{ Items []service.INPXStatus }
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil ||
			response.Code != http.StatusOK || len(payload.Items) != 2 || payload.Items[0].Kind != "books" || payload.Items[1].Kind != "comics" {
			t.Fatalf("неверное состояние INPX: HTTP %d %s %v", response.Code, response.Body, err)
		}
		return payload.Items
	}
	wait := func(books, comics string) []service.INPXStatus {
		t.Helper()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		timeout := time.NewTimer(14 * time.Second)
		defer timeout.Stop()
		for {
			items := status()
			if items[0].State == books && items[1].State == comics {
				return items
			}
			select {
			case <-timeout.C:
				t.Fatalf("ожидалось состояние %s/%s, получено %+v", books, comics, items)
			case <-tick.C:
			}
		}
	}

	if items := status(); items[0].State != "disabled" || items[1].PublishedAt != 0 {
		t.Fatalf("автообновление уже включено: %+v", items)
	}
	indexDir := filepath.Join(data, "indices", source.StableKey(def.ID))
	if err := os.MkdirAll(indexDir, 0700); err != nil {
		t.Fatal(err)
	}
	invalid := filepath.Join(indexDir, "comics.inpx")
	if err := os.WriteFile(invalid, []byte("Сторонний файл"), 0600); err != nil {
		t.Fatal(err)
	}
	app.MarkArchiveActivity()
	def.MaintainINPX = true
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	if items := status(); items[0].State != "pending" || items[0].PublishedAt != 0 {
		t.Fatalf("индекс появился до публикации: %+v", items)
	}
	publication := wait("ready", "error")
	if publication[0].PublishedAt <= 0 || publication[1].PublishedAt != 0 {
		t.Fatalf("ошибка второго индекса скрыла публикацию первого: %+v", publication)
	}
	if read(path+"/comics", "").Code != http.StatusNotFound {
		t.Fatal("неопубликованный файл доступен для скачивания")
	}
	bookSnapshot := read(path+"/books", "")
	if bookSnapshot.Code != http.StatusOK || bookSnapshot.Header().Get("Cache-Control") != "no-store" ||
		bookSnapshot.Header().Get("Content-Disposition") != `attachment; filename="books.inpx"` {
		t.Fatalf("скачивание владельцем: %d %v", bookSnapshot.Code, bookSnapshot.Header())
	}
	if err := os.Remove(invalid); err != nil {
		t.Fatal(err)
	}
	ready := wait("ready", "ready")
	if err := os.Rename(collection, collection+"-offline"); err != nil {
		t.Fatal(err)
	}
	if offline := wait("offline", "offline"); offline[0].PublishedAt != ready[0].PublishedAt ||
		offline[1].PublishedAt != ready[1].PublishedAt {
		t.Fatalf("при отключении потеряна последняя публикация: %+v", offline)
	}
	if response := read(path+"/books", ""); response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), bookSnapshot.Body.Bytes()) {
		t.Fatal("последняя копия книг недоступна при отключении папки")
	}
	def.MaintainINPX = false
	if _, err := app.SaveSource(def); err != nil {
		t.Fatal(err)
	}
	if publication := wait("disabled", "disabled"); publication[0].PublishedAt != ready[0].PublishedAt {
		t.Fatal("отключение автообновления скрыло опубликованный файл")
	}

	device, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	guestAddress := "192.168.45.10:7410"
	guest := NewLANReader(app, netip.MustParseAddrPort(guestAddress), netip.MustParsePrefix("192.168.45.0/24"), "")
	const enable = `{"maintain_inpx":true}`
	requests := []struct{ method, endpoint, body string }{
		{http.MethodGet, path, ""},
		{http.MethodGet, path + "/books", ""},
		{http.MethodPut, path, enable},
	}
	for _, call := range requests {
		req := httptest.NewRequestWithContext(ctx, call.method, "http://"+guestAddress+call.endpoint, strings.NewReader(call.body))
		req.RemoteAddr = "192.168.45.11:40118"
		req.Header.Set("X-LibreShelf-Client", "web")
		response := httptest.NewRecorder()
		guest.ServeHTTP(response, req)
		if response.Code != http.StatusForbidden {
			t.Fatalf("у гостя есть доступ к индексу источника: HTTP %d", response.Code)
		}
	}

	const owner = "synology-owner-token-source-inpx-test"
	mobile := NewMobile(app, owner)
	protected := httptest.NewTLSServer(mobile)
	defer protected.Close()
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	family, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "INPXReader", "reader@example.test", "Проверочный пароль семейной учётной записи")
	if err != nil {
		t.Fatal(err)
	}
	secure := func(method, endpoint, bearer, cookie, input string, want int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, protected.URL+endpoint, strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-LibreShelf-Client", "web")
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: profileCookie, Value: cookie})
		}
		response, err := protected.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want {
			t.Fatalf("HTTPS %s %s: HTTP %d вместо %d (%v): %s", method, endpoint, response.StatusCode, want, err, body)
		}
		return body
	}
	secure(http.MethodGet, path, owner, "", "", http.StatusOK)
	if snapshot := secure(http.MethodGet, path+"/books", owner, "", "", http.StatusOK); !bytes.Equal(snapshot, bookSnapshot.Body.Bytes()) {
		t.Fatal("HTTPS-сеанс владельца получил другой индекс")
	}
	list := func(bearer, cookie string, allowed bool) {
		t.Helper()
		body := secure(http.MethodGet, "/api/v1/sources", bearer, cookie, "", http.StatusOK)
		var payload struct {
			Items []struct {
				ID         string
				INPXAccess bool `json:"inpx_access"`
			}
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		for _, item := range payload.Items {
			if item.ID == def.ID && item.INPXAccess == allowed {
				return
			}
		}
		t.Fatalf("GET /sources: доступ к INPX = %t, ожидалось %t", !allowed, allowed)
	}
	list(owner, "", true)
	list(device.Token, "", false)
	list("", family.Token, false)
	for _, call := range requests {
		secure(call.method, call.endpoint, "", "", call.body, http.StatusUnauthorized)
		secure(call.method, call.endpoint, device.Token, "", call.body, http.StatusForbidden)
		secure(call.method, call.endpoint, "", family.Token, call.body, http.StatusForbidden)
		plain := httptest.NewRequestWithContext(ctx, call.method, "http://192.168.45.10:7411"+call.endpoint, strings.NewReader(call.body))
		plain.RemoteAddr = "192.168.45.11:40118"
		plain.Header.Set("Authorization", "Bearer "+owner)
		plain.Header.Set("X-Forwarded-Proto", "https")
		plain.Header.Set("X-LibreShelf-Client", "web")
		response := httptest.NewRecorder()
		mobile.ServeHTTP(response, plain)
		if response.Code != http.StatusForbidden {
			t.Fatalf("подмена схемы открыла INPX: HTTP %d", response.Code)
		}
	}
	secure(http.MethodPost, "/api/v1/sources", owner, "", "", http.StatusForbidden)
	secure(http.MethodPut, "/api/v1/sources/"+def.ID, owner, "", "", http.StatusForbidden)
	secure(http.MethodPost, "/api/v1/sources/"+def.ID+"/scan", owner, "", "", http.StatusForbidden)
	secure(http.MethodPut, path, owner, "", `{}`, http.StatusBadRequest)
	secure(http.MethodPut, path, owner, "", `{"maintain_inpx":true,"path":"/other"}`, http.StatusBadRequest)
	secure(http.MethodPut, "/api/v1/sources/synthetic-absent/inpx", owner, "", enable, http.StatusNotFound)
	fileSource, err := app.SaveSource(source.Definition{Kind: "files", Path: filepath.Join(collection+"-offline", "Первая книга.txt")})
	if err != nil {
		t.Fatal(err)
	}
	secure(http.MethodPut, "/api/v1/sources/"+fileSource.ID+"/inpx", owner, "", enable, http.StatusBadRequest)
	if unchanged, err := app.FindSource(def.ID); err != nil || !reflect.DeepEqual(def, unchanged) {
		t.Fatalf("недопустимый запрос поменял источник: %+v %v", unchanged, err)
	}
	secure(http.MethodPut, path, owner, "", enable, http.StatusOK)
	def.MaintainINPX = true
	if saved, err := app.FindSource(def.ID); err != nil || !reflect.DeepEqual(def, saved) {
		t.Fatalf("HTTPS-настройка изменила источник сверх признака INPX: %+v %v", saved, err)
	}
	secure(http.MethodPut, path, owner, "", `{"maintain_inpx":false}`, http.StatusOK)
	def.MaintainINPX = false
	if saved, err := app.FindSource(def.ID); err != nil || !reflect.DeepEqual(def, saved) {
		t.Fatalf("HTTPS-настройка не отключила автообновление: %+v %v", saved, err)
	}
}
