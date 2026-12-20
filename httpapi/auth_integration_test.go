package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/web"
)

func TestProfileStateAndVisibilityRefreshFacets(t *testing.T) {
	ctx := t.Context()
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	shared, err := app.ImportBook(ctx, "Общая.txt", strings.NewReader("Первое предложение общей книги. Второе предложение."))
	if err != nil {
		t.Fatal(err)
	}
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "Reader", "reader@example.test", "Достаточно-сложный-пароль")
	if err != nil {
		t.Fatal(err)
	}
	const owner = "owner-test-token-at-least-24-characters"
	api := NewMobile(app, owner)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, "https://127.0.0.1/api/v1"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:4321"
		req.Header.Set("X-LibreShelf-Client", "test")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != http.StatusOK && res.Code != http.StatusNoContent {
			t.Fatalf("%s %s: HTTP %d: %s", method, path, res.Code, res.Body)
		}
		return res
	}
	checkStatus := func(token, want string) {
		t.Helper()
		res := request(http.MethodGet, "/facets", token, "")
		var facets catalog.Facets
		if err := json.Unmarshal(res.Body.Bytes(), &facets); err != nil {
			t.Fatal(err)
		}
		for _, status := range facets.Statuses {
			if status.Value == want && status.Count == 1 && facets.Total == 1 {
				return
			}
		}
		t.Fatalf("ожидалась одна книга в статусе %q: %+v", want, facets.Statuses)
	}

	path := "/books/" + shared.ID
	checkStatus(owner, "unread")
	checkStatus(member.Token, "unread")
	request(http.MethodPatch, path+"/state", owner, `{"status":"planned"}`)
	checkStatus(owner, "planned")
	checkStatus(member.Token, "unread")
	request(http.MethodPost, path+"/open", member.Token, "")
	checkStatus(member.Token, "reading")
	checkStatus(owner, "planned")
	visibilityPath := path + "/copies/visibility"
	if res := request(http.MethodPut, visibilityPath, member.Token, `{"hidden":true}`); res.Code != http.StatusNoContent {
		t.Fatalf("скрытие книги: HTTP %d", res.Code)
	}
	var hidden catalog.Facets
	if err := json.Unmarshal(request(http.MethodGet, "/facets", member.Token, "").Body.Bytes(), &hidden); err != nil {
		t.Fatal(err)
	}
	if hidden.Total != 0 || len(hidden.Formats) != 0 {
		t.Fatalf("скрытая книга осталась в фильтрах: %+v", hidden)
	}
	checkStatus(owner, "planned")
	if res := request(http.MethodPut, visibilityPath, member.Token, `{"hidden":false}`); res.Code != http.StatusNoContent {
		t.Fatalf("возврат скрытой книги: HTTP %d", res.Code)
	}
	checkStatus(member.Token, "reading")
	checkStatus(owner, "planned")
}

func TestFamilyProfilesShareCatalogAndIsolatePersonalData(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	app, err := service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	shared, err := app.ImportBook(ctx, "Общая.txt", strings.NewReader("Первое предложение общей книги. Второе предложение."))
	if err != nil {
		t.Fatal(err)
	}
	const owner = "owner-test-token-at-least-24-characters"
	server := httptest.NewTLSServer(NewMobile(app, owner))
	defer func() { server.Close() }()
	client := server.Client()

	request := func(method, path, token string, input any, status int, out any) *http.Response {
		t.Helper()
		var body io.Reader
		var content string
		switch value := input.(type) {
		case nil:
		case uploadedBook:
			body, content = uploadBook(t, value)
		default:
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			body, content = bytes.NewReader(data), "application/json"
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/api/v1"+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("X-LibreShelf-Client", "test")
		req.Header.Set("Content-Type", content)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: HTTP %d, ожидалось %d: %s (%v)", method, path, resp.StatusCode, status, data, err)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatalf("%s %s: %v (%s)", method, path, err, data)
			}
		}
		return resp
	}

	const password = "Достаточно-сложный-пароль"
	register := func(nickname string) catalog.ProfileSession {
		t.Helper()
		var invite catalog.ProfileInvite
		request("POST", "/auth/invites", owner, nil, 200, &invite)
		input := map[string]string{"invite": invite.Invite, "nickname": nickname, "email": nickname + "@example.test", "password": password}
		var session catalog.ProfileSession
		request("POST", "/auth/register", "", input, 200, &session)
		request("POST", "/auth/register", "", input, 400, nil)
		return session
	}

	first := register("ReaderOne")
	second := register("ReaderTwo")
	var widgets config.Config
	request("GET", "/settings", first.Token, nil, 200, &widgets)
	widgets.Library.HomeSections = []string{}
	widgets.Library.HiddenDiscovery = []string{"opds", "next"}
	request("PUT", "/settings", first.Token, widgets, 200, nil)
	var saved config.Config
	request("GET", "/settings", first.Token, nil, 200, &saved)
	if len(saved.Library.HomeSections) != 0 || !slices.Equal(saved.Library.HiddenDiscovery, widgets.Library.HiddenDiscovery) {
		t.Fatal("профиль не сохранил скрытые виджеты")
	}
	for _, token := range []string{second.Token, owner} {
		var other config.Config
		request("GET", "/settings", token, nil, 200, &other)
		if !slices.Equal(other.Library.HomeSections, config.Default().Library.HomeSections) || len(other.Library.HiddenDiscovery) != 0 {
			t.Fatal("настройки виджетов перешли в чужой профиль")
		}
	}
	id := "/books/" + shared.ID
	request("POST", "/auth/invites", first.Token, nil, 403, nil)
	request("POST", "/maintenance/enrich", first.Token, nil, 403, nil)
	request("PATCH", id+"/state", owner, map[string]any{"status": "finished"}, 200, nil)
	request("PATCH", id+"/state", first.Token, map[string]any{"status": "reading", "favorite": true}, 200, nil)
	request("PATCH", id+"/state", first.Token, map[string]any{"favorite": false, "state_updated_at_base": 0}, 409, nil)
	for _, want := range []struct{ token, status string }{{owner, "finished"}, {first.Token, "reading"}, {second.Token, "unread"}} {
		var rec catalog.Record
		request("GET", id, want.token, nil, 200, &rec)
		if rec.State.Status != want.status {
			t.Fatalf("статус %q, ожидался %q", rec.State.Status, want.status)
		}
	}
	var note catalog.Annotation
	request("POST", id+"/annotations", first.Token, map[string]string{"kind": "note", "text": "Моя личная заметка."}, 200, &note)
	var linked catalog.Annotation
	notePath := "/annotations/" + note.ID
	request("GET", notePath, "", nil, http.StatusUnauthorized, nil)
	noteLookup := request("GET", notePath, first.Token, nil, 200, &linked)
	if linked.ID != note.ID || linked.BookID != shared.ID || noteLookup.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("ссылка не открыла запись текущего профиля: %+v", linked)
	}
	for _, token := range []string{second.Token, owner} {
		var detail map[string]string
		request("GET", notePath, token, nil, 404, &detail)
		if strings.Contains(detail["error"], note.Text) || detail["code"] != "not_found" {
			t.Fatal("ответ раскрыл данные чужой записи")
		}
	}
	request("PATCH", "/annotations/"+note.ID, second.Token, map[string]string{"text": "Чужая правка"}, 404, nil)
	request("PATCH", "/annotations/"+note.ID, first.Token, map[string]any{"text": "Устаревшая правка", "updated_at_base": 0}, 409, nil)
	var secondNotes struct{ Items []catalog.Annotation }
	request("GET", "/annotations", second.Token, nil, 200, &secondNotes)
	if len(secondNotes.Items) != 0 {
		t.Fatal("чужая заметка попала в профиль")
	}
	var shelf catalog.Collection
	request("POST", "/collections", first.Token, map[string]string{"name": "Личная полка"}, 200, &shelf)
	request("POST", "/collections/"+shelf.ID+"/books", first.Token, map[string]any{"book_ids": []string{shared.ID}}, 200, nil)
	var books catalog.Page[catalog.Record]
	request("GET", "/books?collection_id="+shelf.ID, second.Token, nil, 200, &books)
	if books.Total != 0 {
		t.Fatal("чужая полка доступна по идентификатору")
	}

	const secretBook = "СекретнаяКнига"
	var imported struct {
		Items    []service.ImportedBook
		Problems []string
	}
	request("POST", "/imports/books", first.Token, uploadedBook{secretBook + ".txt", "Уникальный текст личного файла для проверки приватной загрузки."}, 200, &imported)
	if len(imported.Items) != 1 || len(imported.Problems) != 0 {
		t.Fatalf("частная книга не добавлена: %+v", imported)
	}
	importedBook := imported.Items[0]
	if !strings.HasPrefix(importedBook.Location.Archive, filepath.Join(dir, "imports", "members", first.Profile.ID)+string(filepath.Separator)) {
		t.Fatalf("неверный личный архив: %s", importedBook.Location.Archive)
	}
	privateID := "/books/" + importedBook.ID
	request("GET", privateID, first.Token, nil, 200, nil)
	request("GET", privateID, second.Token, nil, 404, nil)
	request("GET", privateID, owner, nil, 404, nil)
	request("GET", "/books?q="+secretBook, second.Token, nil, 200, &books)
	if books.Total != 0 {
		t.Fatal("чужая книга появилась в поиске")
	}
	const pageQuery = "/books?sort=title&limit=1&offset=1"
	request("GET", pageQuery, first.Token, nil, 200, &books)
	var preview struct {
		Items []catalog.Record `json:"items"`
		Total *int64           `json:"total"`
	}
	request("GET", pageQuery+"&count=false", first.Token, nil, 200, &preview)
	if books.Total != 2 || len(books.Items) != 1 || preview.Total != nil || len(preview.Items) != 1 || preview.Items[0].ID != books.Items[0].ID {
		t.Fatalf("предпросмотр выдачи расходится со страницей: %v, %v", books, preview)
	}
	request("GET", pageQuery+"&count=false", second.Token, nil, 200, &preview)
	if len(preview.Items) != 0 {
		t.Fatal("чужая книга появилась в предпросмотре выдачи")
	}
	def, err := app.SaveSource(source.Definition{Kind: "files", Path: filepath.Join(dir, "imports"),
		Name: "Обход родительской папки", Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	scan, err := app.ScanSource(def.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := app.Jobs.Wait(ctx, scan.ID); err != nil || result.State != "completed" {
		t.Fatalf("не завершился рекурсивный обход: %+v, %v", result, err)
	}
	request("GET", "/books?q="+secretBook, second.Token, nil, 200, &books)
	if books.Total != 0 {
		t.Fatal("общий обход раскрывает файлы из личных архивов")
	}
	var opened service.ReadingSession
	request("POST", privateID+"/open", first.Token, nil, 200, &opened)
	chapter := fmt.Sprintf("/reader/%s/chapters/0", opened.ID)
	request("GET", chapter, first.Token, nil, 200, nil)
	request("GET", chapter, second.Token, nil, 400, nil)
	locate := "/reader/" + opened.ID + "/locate"
	request("POST", locate, first.Token, opened.Position, 200, nil)
	request("POST", locate, second.Token, opened.Position, 400, nil)
	request("POST", locate, owner, opened.Position, 400, nil)
	request("POST", "/reader/"+opened.ID+"/narration", second.Token, narrationRange{End: 12}, 404, nil)
	request("POST", "/reader/"+opened.ID+"/narration", first.Token, map[string]any{"end": 12, "text": "Произвольный ввод"}, 400, nil)
	request("DELETE", "/reader/"+opened.ID, second.Token, nil, 200, nil)
	request("GET", chapter, first.Token, nil, 200, nil)

	var setup catalog.TOTPSetup
	request("POST", "/auth/totp/setup", first.Token, map[string]string{"password": password}, 200, &setup)
	if !strings.HasPrefix(setup.URI, "otpauth://totp/") {
		t.Fatalf("неверный URI настройки: %s", setup.URI)
	}
	step := time.Now().Unix() / 30
	request("POST", "/auth/totp/enable", first.Token, map[string]string{"code": profileTestTOTP(t, setup.Secret, step)}, 200, nil)
	body := map[string]any{"login": strings.ToLower(first.Profile.Email), "password": password}
	var challenge struct{ Code string }
	request("POST", "/auth/login", "", body, 401, &challenge)
	if challenge.Code != "totp_required" {
		t.Fatalf("нет запроса второго фактора: %q", challenge.Code)
	}
	body["code"] = profileTestTOTP(t, setup.Secret, step+1)
	var authenticated catalog.ProfileSession
	request("POST", "/auth/login", "", body, 200, &authenticated)
	request("POST", "/auth/login", "", body, 401, nil)
	if authenticated.Profile.ID != first.Profile.ID || !authenticated.Profile.TwoFactor {
		t.Fatalf("неверная подтверждённая учётная запись: %+v", authenticated.Profile)
	}

	login := map[string]any{"login": second.Profile.Nickname, "password": password, "cookie": true}
	response := request("POST", "/auth/login", "", login, 200, &authenticated)
	cookies := response.Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || authenticated.Token != "" {
		t.Fatal("веб-сеанс не защищён флагами cookie или раскрывает токен")
	}

	plain := httptest.NewRequest("POST", "http://192.168.1.20:7410/api/v1/auth/login", strings.NewReader("{}"))
	plain.RemoteAddr = "192.168.1.21:60000"
	plain.Header.Set("X-LibreShelf-Client", "test")
	plainResponse := httptest.NewRecorder()
	NewMobile(app, owner).ServeHTTP(plainResponse, plain)
	if plainResponse.Code != 403 || !strings.Contains(plainResponse.Body.String(), "upgrade_required") {
		t.Fatalf("незащищённый вход не заблокирован: %d %s", plainResponse.Code, plainResponse.Body.String())
	}

	comicDef, err := app.SaveSource(source.Definition{ID: "comics", Kind: "files", Path: t.TempDir(),
		ComicSeriesAliases: []book.ComicSeriesAlias{{Variant: "Night Coast", Series: "Берег"}}})
	if err != nil {
		t.Fatal(err)
	}
	comicFile := filepath.Join(comicDef.Path, "private.cbz")
	comicBytes := []byte("Проверочный исходник комикса")
	if err := os.WriteFile(comicFile, comicBytes, 0600); err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: comicDef.ID, Key: "private", Format: "cbz", Location: source.Locator{Path: comicFile},
		Size: int64(len(comicBytes)), Metadata: book.Metadata{Title: "Выпуск", Series: "Берег", SeriesNumber: "012"}}
	if err := app.Catalog.UpsertBatch(catalog.WithProfile(ctx, first.Profile.ID), []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	comicID := catalog.ID(entry.SourceID, entry.Key)
	checkAliases := "/health?comic_issue_details=1&comic_alias_book=" + comicID
	request("GET", checkAliases, "", nil, http.StatusUnauthorized, nil)
	for _, token := range []string{first.Token, second.Token, owner} {
		var health struct {
			Aliases map[string][]string               `json:"comic_aliases"`
			Details map[string]book.ComicIssueDetails `json:"comic_issue_details"`
		}
		request("GET", checkAliases, token, nil, 200, &health)
		aliases, present := health.Aliases[comicID]
		if health.Aliases == nil || present != (token == first.Token) || present && (len(aliases) != 1 || aliases[0] != "Night Coast") {
			t.Fatalf("проверка вариантов нарушила границу профиля: %+v", health.Aliases)
		}
		if issue, present := health.Details[comicID]; present != (token == first.Token) || present && issue.Number != "012" {
			t.Fatalf("сведения о выпуске нарушили границу профиля: %+v", health.Details)
		}
	}
	verify := func(token, proof string, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/books/"+comicID, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(web.ComicContentProofHeader, proof)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		echo := resp.Header.Get(web.ComicContentProofHeader)
		if resp.StatusCode != status || status == http.StatusOK && echo != proof || status != http.StatusOK && echo != "" {
			t.Fatalf("сверка скачанного выпуска: HTTP %d, ожидалось %d, подтверждение %q", resp.StatusCode, status, echo)
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(comicBytes))
	verify(first.Token, digest, http.StatusOK)
	verify(first.Token, "invalid", http.StatusBadRequest)
	verify("", digest, http.StatusUnauthorized)
	verify(first.Token, strings.Repeat("0", 64), http.StatusConflict)
	verify(second.Token, digest, http.StatusNotFound)
	verify(owner, digest, http.StatusNotFound)

	server.Close()
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app, err = service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	server = httptest.NewTLSServer(NewMobile(app, owner))
	client = server.Client()
	request("GET", "/auth/profile", first.Token, nil, 200, nil)
	request("GET", privateID, first.Token, nil, 200, nil)
	request("POST", "/auth/logout", first.Token, nil, 200, nil)
	request("GET", "/auth/profile", first.Token, nil, 401, nil)
}

type uploadedBook struct{ name, text string }

func uploadBook(t *testing.T, book uploadedBook) (io.Reader, string) {
	t.Helper()
	b := new(bytes.Buffer)
	writer := multipart.NewWriter(b)
	part, err := writer.CreateFormFile("files", book.name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, book.text); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b, writer.FormDataContentType()
}

func profileTestTOTP(t *testing.T, secret string, step int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	code := mac.Sum(nil)
	offset := code[len(code)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(code[offset:])&0x7fffffff)%1000000)
}
