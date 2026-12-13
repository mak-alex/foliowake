package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/jobs"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/inpx"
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
	const aliasPayload = `{"comic_series_aliases":[{"variant":"Night Coast","series":"Берег"}]}`
	aliasPath := "/api/v1/sources/" + def.ID + "/comic-aliases"
	metadataPath := "/api/v1/books/" + catalog.ID(def.ID, "file:Первая книга.txt") + "/metadata"
	requests := []struct{ method, endpoint, body string }{
		{http.MethodGet, path, ""},
		{http.MethodGet, path + "/books", ""},
		{http.MethodPut, path, enable},
		{http.MethodPost, path + "/folders/synthetic/enrich", "{}"},
		{http.MethodDelete, path + "/folders/synthetic/enrich?job_id=synthetic", ""},
		{http.MethodPut, aliasPath, aliasPayload},
		{http.MethodPost, aliasPath + "/scan", "{}"},
		{http.MethodPatch, metadataPath, `{"title":"Чужое изменение"}`},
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
		if endpoint == "/api/v1/settings" && (response.Header.Get(bookMetadataEditFlag) == "1") != (bearer == owner) {
			t.Fatal("настройки неверно объявили право правки сведений")
		}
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
				ID               string
				INPXAccess       bool `json:"inpx_access"`
				ComicAliasAccess bool `json:"comic_alias_access"`
			}
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		for _, item := range payload.Items {
			if item.ID == def.ID && item.INPXAccess == allowed && item.ComicAliasAccess == allowed {
				return
			}
		}
		t.Fatalf("GET /sources: доступ к INPX = %t, ожидалось %t", !allowed, allowed)
	}
	list(owner, "", true)
	list(device.Token, "", false)
	list("", family.Token, false)
	secure(http.MethodGet, "/api/v1/settings", owner, "", "", http.StatusOK)
	secure(http.MethodGet, "/api/v1/settings", device.Token, "", "", http.StatusOK)
	secure(http.MethodGet, "/api/v1/settings", "", family.Token, "", http.StatusOK)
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

	// Один PNG в несжатом RAR4, сформированном как в format/cbr/cbr_test.go.
	const fixture = "UmFyIRoHAM+QcwAADQAAAAAAAABLoHQAgCUASQAAAEkAAAADRijihwAAAAAUMAUApIEAADEucG5niVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGOYHWEIRAwQCgAhpgSRczeo2wAAAABJRU5ErkJgggSwewAABwA="
	archive, err := base64.StdEncoding.DecodeString(fixture)
	if err != nil {
		t.Fatal(err)
	}
	comics := t.TempDir()
	const folder = "Подборки/Первый том"
	collectionFolder := filepath.Join(comics, filepath.FromSlash(folder))
	if err := os.MkdirAll(collectionFolder, 0700); err != nil {
		t.Fatal(err)
	}
	const filename = "Night Coast 007.cbr"
	original := filepath.Join(collectionFolder, filename)
	if err := os.WriteFile(original, archive, 0400); err != nil {
		t.Fatal(err)
	}
	comicSource, err := app.SaveSource(source.Definition{Path: comics, Kind: "files", Enabled: true, Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	job, err = app.ScanSource(comicSource.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("первичный обход CBR: %+v %v", done, err)
	}
	comicID := catalog.ID(comicSource.ID, "file:"+folder+"/"+filename)
	secure(http.MethodPost, "/api/v1/books/"+comicID+"/open", owner, "", "{}", http.StatusOK)
	before, err := app.Catalog.Get(ctx, comicID)
	if err != nil || before.Format != "cbr" || before.Metadata.Series != "" || before.CoverSource != "embedded" {
		t.Fatalf("исходный CBR без ComicInfo: %+v %v", before, err)
	}
	if _, err := app.Catalog.PatchState(ctx, comicID, catalog.StatePatch{Position: &book.Position{Page: 1, Fraction: .5}}); err != nil {
		t.Fatal(err)
	}
	comicPath := "/api/v1/sources/" + comicSource.ID + "/comic-aliases"
	secure(http.MethodPut, comicPath, owner, "", `{"comic_series_aliases":[],"path":"/other"}`, http.StatusBadRequest)
	secure(http.MethodPut, comicPath, owner, "", aliasPayload, http.StatusOK)
	for _, token := range []string{owner, device.Token, family.Token} {
		list := secure(http.MethodGet, "/api/v1/sources", token, "", "", http.StatusOK)
		if bytes.Contains(list, []byte("Night Coast")) != (token == owner) {
			t.Fatal("список источников раскрыл варианты профилю без доступа")
		}
	}
	comicSource.ComicSeriesAliases = []book.ComicSeriesAlias{{Variant: "Night Coast", Series: "Берег"}}
	if saved, err := app.FindSource(comicSource.ID); err != nil || !reflect.DeepEqual(comicSource, saved) {
		t.Fatalf("правка поменяла настройки сверх вариантов: %+v %v", saved, err)
	}
	var scan jobs.Snapshot
	if err := json.Unmarshal(secure(http.MethodPost, comicPath+"/scan", owner, "", "{}", http.StatusOK), &scan); err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, scan.ID); err != nil || done.State != "completed" {
		t.Fatalf("обход CBR с вариантом: %+v %v", done, err)
	}
	var books catalog.Page[catalog.Record]
	search := "/api/v1/books?q=" + url.QueryEscape("Night Coast #7")
	if err := json.Unmarshal(secure(http.MethodGet, search, owner, "", "", http.StatusOK), &books); err != nil || books.Total != 1 || len(books.Items) != 1 {
		t.Fatalf("поиск CBR по варианту: %+v %v", books, err)
	}
	updated := books.Items[0]
	if updated.ID != comicID || updated.Metadata.Series != "Берег" || updated.Metadata.SeriesNumber != "007" ||
		updated.CoverSource != before.CoverSource || updated.State.Position.Fraction != .5 {
		t.Fatalf("обход потерял идентичность, обложку или прогресс: %+v", updated)
	}
	var reopened service.ReadingSession
	if err := json.Unmarshal(secure(http.MethodPost, "/api/v1/books/"+updated.ID+"/open", owner, "", "{}", http.StatusOK), &reopened); err != nil || reopened.Pages != 1 {
		t.Fatalf("повторное открытие CBR: %+v %v", reopened, err)
	}
	page := secure(http.MethodGet, "/api/v1/reader/"+reopened.ID+"/pages/1", owner, "", "", http.StatusOK)
	if !bytes.HasPrefix(page, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("после обхода читалка не вернула страницу CBR")
	}
	comicMetadata := "/api/v1/books/" + comicID + "/metadata"
	secure(http.MethodPatch, comicMetadata, owner, "", `{"location":{"path":"/other"}}`, http.StatusBadRequest)
	var edited catalog.Record
	if err := json.Unmarshal(secure(http.MethodPatch, comicMetadata, owner, "", `{"title":"Уточнённый выпуск","series_volume":"2","series_number":"7A"}`, http.StatusOK), &edited); err != nil ||
		edited.Metadata.Title != "Уточнённый выпуск" || edited.Metadata.SeriesVolume != "2" || edited.Metadata.SeriesNumber != "7A" ||
		edited.MetadataState != "manual" || edited.Location != before.Location {
		t.Fatalf("защищённая правка не сохранила запись CBR: %+v %v", edited, err)
	}
	if unchanged, err := os.ReadFile(original); err != nil || !bytes.Equal(unchanged, archive) {
		t.Fatalf("обход или ручная правка изменили оригинал CBR: %v", err)
	}

	folderRoute := "/api/v1/sources/" + comicSource.ID + "/inpx"
	folderID := source.StableKey(folder)
	folderDownload := folderRoute + "/comics?folder=" + folderID
	const selectFolder = `{"maintain_inpx":false,"inpx_folders":["` + folder + `"]}`
	for _, input := range []string{
		`{"maintain_inpx":false,"inpx_folders":["../outside"]}`,
		`{"maintain_inpx":false,"inpx_folders":["несуществующая папка"]}`,
	} {
		secure(http.MethodPut, folderRoute, owner, "", input, http.StatusBadRequest)
	}
	for _, token := range []string{device.Token, family.Token} {
		secure(http.MethodPut, folderRoute, token, "", selectFolder, http.StatusForbidden)
		secure(http.MethodGet, folderDownload, token, "", "", http.StatusForbidden)
	}
	secure(http.MethodPut, folderRoute, owner, "", selectFolder, http.StatusOK)
	folderStatus := func() service.SourceINPXView {
		t.Helper()
		var view service.SourceINPXView
		if err := json.Unmarshal(secure(http.MethodGet, folderRoute, owner, "", "", http.StatusOK), &view); err != nil {
			t.Fatal(err)
		}
		return view
	}
	waitForFolder := func(state string) {
		t.Helper()
		timer := time.NewTimer(14 * time.Second)
		defer timer.Stop()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			view := folderStatus()
			if view.MaintainINPX || len(view.Items) != 2 || view.Items[1].State != "disabled" || len(view.Folders) != 1 ||
				view.Folders[0].ID != folderID || view.Folders[0].Path != folder || len(view.Folders[0].Items) != 2 {
				t.Fatalf("ошибка настройки отдельной подпапки: %+v", view)
			}
			if item := view.Folders[0].Items[1]; item.Kind == "comics" && item.State == state && item.PublishedAt > 0 {
				return
			}
			select {
			case <-timer.C:
				t.Fatalf("состояние отдельного индекса не стало %s: %+v", state, view.Folders[0])
			case <-tick.C:
			}
		}
	}
	waitForFolder("ready")
	for _, invalid := range []string{"", source.StableKey("Другая папка"), folderID + "&folder=" + folderID} {
		secure(http.MethodGet, folderRoute+"/comics?folder="+invalid, owner, "", "", http.StatusNotFound)
	}
	if list := secure(http.MethodGet, "/api/v1/sources", device.Token, "", "", http.StatusOK); bytes.Contains(list, []byte(folder)) {
		t.Fatal("список источников раскрыл подпапку другому профилю")
	}
	index := filepath.Join(t.TempDir(), "folder.inpx")
	indexBytes := secure(http.MethodGet, folderDownload, owner, "", "", http.StatusOK)
	if err := os.WriteFile(index, indexBytes, 0600); err != nil {
		t.Fatal(err)
	}
	entries := 0
	if err := inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: collectionFolder}, func(entry source.Entry) error {
		entries++
		if entry.Format != "cbr" || entry.Location.Path != original || entry.Metadata.Title != edited.Metadata.Title || entry.Metadata.SeriesNumber != "7A" {
			t.Fatalf("отдельный индекс изменил путь или не сохранил правку: %+v", entry)
		}
		return nil
	}); err != nil || entries != 1 {
		t.Fatalf("отдельный индекс должен содержать один выпуск: %d %v", entries, err)
	}
	offlineFolder := collectionFolder + "-offline"
	if err := os.Rename(collectionFolder, offlineFolder); err != nil {
		t.Fatal(err)
	}
	waitForFolder("offline")
	if downloaded := secure(http.MethodGet, folderDownload, owner, "", "", http.StatusOK); !bytes.Equal(downloaded, indexBytes) {
		t.Fatal("при отключении подпапки изменился последний рабочий индекс")
	}
	if err := os.Rename(offlineFolder, collectionFolder); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(collectionFolder, "Night Coast 008.cbr")
	if err := os.WriteFile(second, archive, 0400); err != nil {
		t.Fatal(err)
	}
	job, err = app.ScanSource(comicSource.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done, err := app.Jobs.Wait(ctx, job.ID); err != nil || done.State != "completed" {
		t.Fatalf("повторный обход CBR: %+v %v", done, err)
	}
	waitForFolder("ready")
	if err := os.WriteFile(index, secure(http.MethodGet, folderDownload, owner, "", "", http.StatusOK), 0600); err != nil {
		t.Fatal(err)
	}
	var nextPaths []string
	if err := inpx.New().Scan(ctx, source.Definition{Path: index, ArchiveRoot: collectionFolder}, func(entry source.Entry) error {
		nextPaths = append(nextPaths, entry.Location.Path)
		return nil
	}); err != nil || !reflect.DeepEqual(nextPaths, []string{original, second}) {
		t.Fatalf("после обхода отдельный индекс не добавил следующий выпуск: %v %v", nextPaths, err)
	}
	secure(http.MethodPut, folderRoute, owner, "", enable, http.StatusOK)
	if view := folderStatus(); len(view.Folders) != 1 || view.Folders[0].ID != folderID {
		t.Fatalf("старый запрос без списка потерял подпапку: %+v", view)
	}
	secure(http.MethodPut, folderRoute, owner, "", `{"maintain_inpx":false,"inpx_folders":[]}`, http.StatusOK)
	if view := folderStatus(); len(view.Folders) != 0 {
		t.Fatalf("пустой список не убрал подпапку: %+v", view)
	}
	secure(http.MethodGet, folderDownload, owner, "", "", http.StatusNotFound)
}
