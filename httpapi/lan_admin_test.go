package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/service"
	"libreshelf/source"
)

const testLANPassword = "Тестовая полка 123"
const testLANAddr = "192.168.41.10:17410"
const testLANPeer = "192.168.41.20:52495"

func TestLANAdminPasswordFile(t *testing.T) {
	for _, bad := range []string{"", "12345678901", testLANPassword + " ", " " + testLANPassword, testLANPassword + "\x00", testLANPassword + "\u00a0", "\u2007" + testLANPassword, testLANPassword + "\u0081", strings.Repeat("я", 129), testLANPassword + "\xff"} {
		if _, err := HashLANAdminPassword(bad); err == nil {
			t.Fatal("invalid password accepted")
		}
	}
	first, err := HashLANAdminPassword(testLANPassword)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashLANAdminPassword(testLANPassword)
	if err != nil || first == second || strings.Contains(first, testLANPassword) {
		t.Fatal("password material not protected with a fresh salt")
	}
	path := filepath.Join(t.TempDir(), "admin.hash")
	for _, bad := range []string{testLANPassword, first + "!\n", strings.Repeat("x", 1024), first[:len(first)-1] + "z", first + "\n" + second} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadLANAdminPassword(path); err == nil {
			t.Fatal("invalid file accepted")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte(first), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, path+".link"); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadLANAdminPassword(path + ".link"); err == nil {
			t.Fatal("symbolic link accepted")
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadLANAdminPassword(path); err == nil {
			t.Fatal("public file accepted")
		}
	}
}

func TestLANAdminHTTP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("DSM requires POSIX file permissions")
	}
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, id := range []string{"shelf", "hidden", "managed-books"} {
		folder := t.TempDir()
		if _, err := app.SaveSource(source.Definition{ID: id, Name: id, Kind: "files", Path: folder, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(folder, id+".txt")
		if err := os.WriteFile(path, []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
		item := source.Entry{SourceID: id, Key: id, Format: "txt", Size: int64(len(id)), Availability: "present",
			Metadata: book.Metadata{Title: "Book-" + id}, Location: source.Locator{Path: path}}
		if err := app.Catalog.UpsertBatch(t.Context(), []source.Entry{item}, 0); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := HashLANAdminPassword(testLANPassword)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "admin.hash")
	if err := os.WriteFile(file, []byte(hash+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	password, err := LoadLANAdminPassword(file)
	if err != nil {
		t.Fatal(err)
	}
	subnet := netip.MustParsePrefix("192.168.41.0/24")
	addr := netip.MustParseAddrPort(testLANAddr)
	guest := NewLANReader(app, addr, subnet, "")
	lan := NewLANReaderWithAdmin(app, addr, subnet, "", nil, password)
	mobile := NewMobile(app, "synthetic-owner-token-123456789")
	call := func(s http.Handler, method, path, data string, cookie *http.Cookie, expected int, change ...func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(data))
		r.Host = testLANAddr
		r.RemoteAddr = testLANPeer
		r.Header.Set("X-LibreShelf-Client", "web")
		r.Header.Set("Origin", "http://"+r.Host)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		for _, edit := range change {
			edit(r)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, expected)
		}
		return w
	}
	const login = "{\"username\":\"admin\",\"password\":\"" + testLANPassword + "\"}"
	const selectShelf = "{\"selected\":[\"shelf\"]}"
	if call(guest, "GET", "/api/v1/settings", "", nil, 200).Header().Get(lanAdminHeader) != "" {
		t.Fatal("opt-in default changed")
	}
	call(guest, "POST", lanAdminSessionPath, login, nil, 403)
	call(guest, "PUT", opdsPublicationPath, selectShelf, nil, 403)
	call(mobile, "POST", lanAdminSessionPath, login, nil, 401)
	settings := call(lan, "GET", "/api/v1/settings", "", nil, 200)
	if settings.Header().Get(lanAdminHeader) != "1" || settings.Header().Get("X-LibreShelf-Access") != "lan-reader" || settings.Header().Get(opdsPublicationFlag) != "" || strings.Contains(settings.Body.String(), hash) {
		t.Fatal("guest capability mismatch")
	}
	call(lan, "GET", opdsPublicationPath, "", nil, 401)
	call(lan, "GET", lanReaderPolicyPath, "", nil, 401)
	for _, edit := range []func(*http.Request){
		func(r *http.Request) { r.Host = "other.example" },
		func(r *http.Request) { r.RemoteAddr = "192.168.42.20:4444" },
		func(r *http.Request) { r.Header.Set("X-Real-IP", "192.168.41.3") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.168.41.3") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Header.Set("Origin", "http://example.org") },
		func(r *http.Request) { r.Header.Set("X-LibreShelf-Client", "android") },
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer synthetic-owner-token-123456789") },
	} {
		call(lan, "POST", lanAdminSessionPath, login, nil, 403, edit)
	}
	call(lan, "POST", lanAdminSessionPath, strings.Repeat("x", 2049), nil, 413)
	call(lan, "POST", lanAdminSessionPath, login, nil, 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	call(lan, "POST", lanAdminSessionPath, strings.Replace(login, "admin", "owner", 1), nil, 401)
	call(lan, "POST", lanAdminSessionPath, strings.Replace(login, testLANPassword, "different", 1), nil, 401)
	start := call(lan, "POST", lanAdminSessionPath, login, nil, 200)
	if !strings.Contains(start.Body.String(), `"remaining_seconds":900`) {
		t.Fatal("login did not return the session lifetime")
	}
	cookies := start.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].MaxAge != 900 || cookies[0].Path != "/api/v1/" || strings.Contains(start.Body.String(), cookies[0].Value) {
		t.Fatal("invalid session cookie")
	}
	session := cookies[0]
	if !strings.Contains(call(lan, "GET", lanAdminSessionPath, "", session, 200).Body.String(), "true") {
		t.Fatal("session missing")
	}
	call(lan, "GET", opdsPublicationPath, "", session, 401, func(r *http.Request) { r.RemoteAddr = "192.168.41.22:4455" })
	call(lan, "DELETE", opdsPublicationPath, "", session, 403, func(r *http.Request) { r.Header.Del("Origin") })
	call(lan, "PUT", "/api/v1/settings", "{}", session, 403)
	call(lan, "POST", "/api/v1/sources", "{}", session, 403)
	call(lan, "GET", "/api/v1/auth/profile", "", session, 403)
	call(mobile, "GET", opdsPublicationPath, "", session, 401)
	call(lan, "PUT", lanReaderPolicyPath, selectShelf, session, 200)
	state := call(lan, "GET", opdsPublicationPath, "", session, 200).Body.String()
	if strings.Contains(state, "hidden") || strings.Contains(state, "managed-books") || !strings.Contains(state, "shelf") {
		t.Fatal("non-guest sources exposed")
	}
	call(lan, "PUT", opdsPublicationPath, strings.Replace(selectShelf, "shelf", "hidden", 1), session, 400)

	const securePassword = "synthetic-https-opds"
	def, _ := app.FindSource("hidden")
	_, _, sourceKey := opdsSourceRoot(def)
	if err := app.Catalog.SaveOPDSPublication(t.Context(), catalog.OPDSPublication{PasswordHash: sha256.Sum256([]byte(securePassword)), Sources: map[string]string{"hidden": sourceKey}}); err != nil {
		t.Fatal(err)
	}
	basic := func(value string) func(*http.Request) {
		return func(r *http.Request) { r.SetBasicAuth(opdsUsername, value) }
	}
	call(lan, "GET", opdsPath, "", nil, 404, basic(securePassword))
	published := call(lan, "PUT", opdsPublicationPath, selectShelf, session, 200)
	var grant struct{ Password string }
	if err := json.Unmarshal(published.Body.Bytes(), &grant); err != nil || grant.Password == "" {
		t.Fatal("no OPDS password")
	}
	for _, path := range []string{opdsPath, opds2Path} {
		call(lan, "GET", path, "", session, 401)
		call(lan, "GET", path, "", nil, 401, basic(testLANPassword))
		call(lan, "GET", path, "", nil, 401, basic(securePassword))
		call(guest, "GET", path, "", nil, 404, basic(grant.Password))
		call(lan, "GET", path, "", nil, 403, basic(grant.Password), func(r *http.Request) { r.Header.Set("Forwarded", "for=192.168.41.30") })
		feed := call(lan, "GET", path, "", nil, 200, basic(grant.Password)).Body.String()
		if !strings.Contains(feed, "Book-shelf") || strings.Contains(feed, "Book-hidden") {
			t.Fatal("incorrect HTTP catalogue scope")
		}
	}
	reboot := NewLANReaderWithAdmin(app, addr, subnet, "", nil, password)
	call(reboot, "GET", lanReaderPolicyPath, "", session, 401)
	call(reboot, "GET", opds2Path, "", nil, 200, basic(grant.Password))
	firstPassword := grant.Password
	rotated := call(lan, "PUT", opdsPublicationPath, selectShelf, session, 200)
	if err := json.Unmarshal(rotated.Body.Bytes(), &grant); err != nil || firstPassword == grant.Password {
		t.Fatal("failed to rotate password")
	}
	call(lan, "GET", opdsPath, "", nil, 401, basic(firstPassword))
	id := catalog.ID("shelf", "shelf")
	download := opdsPath + "/books/" + id + "/download/" + id + ".txt"
	if call(lan, "GET", download, "", nil, 200, basic(grant.Password)).Body.String() != "shelf" {
		t.Fatal("wrong acquisition")
	}
	call(lan, "PUT", lanReaderPolicyPath, "{\"selected\":[]}", session, 200)
	call(lan, "GET", download, "", nil, 404, basic(grant.Password))
	if strings.Contains(call(lan, "GET", opds2Path, "", nil, 200, basic(grant.Password)).Body.String(), "Book-shelf") {
		t.Fatal("source remained visible")
	}
	call(lan, "DELETE", opdsPublicationPath, "", session, 200)
	call(lan, "GET", opds2Path, "", nil, 404, basic(grant.Password))
	secure, err := app.Catalog.OPDSPublication(t.Context())
	if err != nil || secure.PasswordHash != sha256.Sum256([]byte(securePassword)) || secure.Sources["hidden"] != sourceKey {
		t.Fatal("HTTPS publication changed")
	}
	call(lan, "DELETE", lanAdminSessionPath, "", session, 200)
	call(lan, "GET", lanReaderPolicyPath, "", session, 401)
}

func TestLANAdminExpiresAndThrottles(t *testing.T) {
	admin := &lanAdmin{sessions: make(map[[sha256.Size]byte]lanAdminSession)}
	r := httptest.NewRequest("GET", lanAdminSessionPath, nil)
	r.RemoteAddr = testLANPeer
	key := admin.issue(netip.MustParseAddrPort(testLANPeer).Addr())
	r.AddCookie(&http.Cookie{Name: lanAdminCookie, Value: key})
	if admin.remaining(r, false) <= 0 {
		t.Fatal("session not issued")
	}
	hash := sha256.Sum256([]byte(key))
	record := admin.sessions[hash]
	record.expires = time.Now().Add(75 * time.Second)
	admin.sessions[hash] = record
	check := func(active bool, maxSeconds int) {
		t.Helper()
		w := httptest.NewRecorder()
		admin.session(w, r)
		var status struct {
			Active  bool `json:"active"`
			Seconds int  `json:"remaining_seconds"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Active != active ||
			status.Seconds > maxSeconds || active && status.Seconds <= 0 || !active && status.Seconds != 0 {
			t.Fatalf("incorrect remaining time: %s", w.Body.String())
		}
	}
	check(true, 75)
	if !admin.sessions[hash].expires.Equal(record.expires) {
		t.Fatal("checking the session extended it")
	}
	record.expires = time.Now().Add(-time.Second)
	admin.sessions[hash] = record
	check(false, 0)
	if len(admin.sessions) != 0 {
		t.Fatal("expired session retained")
	}
	for range 12 {
		if !admin.loginLimit.acquire(r) {
			t.Fatal("unexpected early limit")
		}
		admin.loginLimit.release()
		if !admin.opdsLimit.acquire(r) {
			t.Fatal("unexpected early OPDS limit")
		}
		admin.opdsLimit.release()
	}
	if !admin.opdsBlocked(r) {
		t.Fatal("no OPDS blocking after repeated incorrect passwords")
	}
	post := httptest.NewRequest("POST", lanAdminSessionPath, strings.NewReader("{}"))
	post.RemoteAddr = testLANPeer
	w := httptest.NewRecorder()
	admin.session(w, post)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("no login throttle")
	}
}
