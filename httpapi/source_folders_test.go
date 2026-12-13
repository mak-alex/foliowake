package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/service"
	"libreshelf/source"
	"libreshelf/source/files"
)

func TestSourceFolderCatalogScope(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "private owner root")
	app, err := service.New(ctx, service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	const folder, twin = "private-a/Комиксы", "private-b/Комиксы"
	const shared, hidden = "shared-books", "hidden-books"
	for _, name := range []string{folder, twin} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{shared, hidden} {
		if _, err := app.SaveSource(source.Definition{ID: id, Name: id, Kind: "files", Path: root, Enabled: true, Recursive: true}); err != nil {
			t.Fatal(err)
		}
		if err := app.SetSourceINPXWithFolders(ctx, id, false, []string{folder, twin}); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Settings.Update(func(c *config.Config) error {
		c.LANReaderSources = []string{shared}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	loose := func(id, rel, title, format string) source.Entry {
		return source.Entry{SourceID: id, Key: "file:" + rel, Format: format, Metadata: book.Metadata{Title: title},
			Location: source.Locator{Path: filepath.Join(root, filepath.FromSlash(rel))}, Availability: "present"}
	}
	first := loose(shared, folder+"/first.cbr", "Orbit Alpha", "cbr")
	first.Metadata.Series, first.Metadata.SeriesNumber = "Orbit Legends", "001"
	memberPath := folder + "/volume.zip"
	archive := source.Entry{SourceID: shared, Key: files.ZIPMemberKey(memberPath, "issue.cbr"), Format: "cbr",
		Metadata: book.Metadata{Title: "Orbit Beta"}, Availability: "present",
		Location: source.Locator{Archive: filepath.Join(root, filepath.FromSlash(memberPath)), Member: "issue.cbr"}}
	stale := loose(shared, folder+"/stale.cbr", "Orbit Stale", "cbr")
	stale.Location.Path = filepath.Join(root+"-rebound", filepath.FromSlash(folder), "stale.cbr")
	stale.Metadata.Series, stale.Metadata.SeriesNumber = first.Metadata.Series, first.Metadata.SeriesNumber
	deleted := loose(shared, folder+"/deleted.cbr", "Orbit Deleted", "cbr")
	deleted.IndexDeleted = true
	entries := []source.Entry{first, archive, stale, deleted,
		loose(shared, folder+"/other.cbz", "Orbit Other format", "cbz"),
		loose(shared, folder+" Extra/sibling.cbr", "Orbit Sibling", "cbr"),
		loose(hidden, folder+"/hidden.cbr", "Orbit Hidden source", "cbr"),
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 1); err != nil {
		t.Fatal(err)
	}
	private := loose(shared, folder+"/private.cbr", "Orbit Private", "cbr")
	if err := app.Catalog.UpsertBatch(catalog.WithProfile(ctx, catalog.NewID()), []source.Entry{private}, 1); err != nil {
		t.Fatal(err)
	}
	invite, err := app.Catalog.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	family, err := app.Catalog.RegisterProfile(ctx, invite.Invite, "FolderReader", "folder-reader@example.test", "Проверочный пароль для доступа к подборке")
	if err != nil {
		t.Fatal(err)
	}
	profile := catalog.WithProfile(ctx, family.Profile.ID)
	firstID := catalog.ID(shared, first.Key)
	if _, err := app.Catalog.PatchState(profile, firstID, catalog.StatePatch{Position: &book.Position{Fraction: .5}}); err != nil {
		t.Fatal(err)
	}
	smart, err := app.Catalog.SaveCollection(profile, catalog.Collection{Name: "Умная полка", Query: "q=Orbit&format=cbr&sort=title"})
	if err != nil {
		t.Fatal(err)
	}
	const address, ownerToken = "192.168.45.10", "folder-scope-test-owner-access-token"
	mobile := NewMobile(app, ownerToken)
	guest := NewLANReader(app, netip.MustParseAddrPort(address+":7410"), netip.MustParsePrefix("192.168.45.0/24"), "")
	request := func(role, method, endpoint, input string, expected int) string {
		t.Helper()
		requestPath := "https://" + address + ":7411" + endpoint
		target := mobile
		if role == "guest" {
			requestPath, target = endpoint, guest
		}
		req := httptest.NewRequestWithContext(ctx, method, requestPath, strings.NewReader(input))
		if role == "guest" {
			req.Host = address + ":7410"
		}
		req.RemoteAddr = "192.168.45.11:40118"
		req.Header.Set("X-LibreShelf-Client", "web")
		req.Header.Set("Content-Type", "application/json")
		if role == "owner" {
			req.Header.Set("Authorization", "Bearer "+ownerToken)
		} else if role == "family" {
			req.AddCookie(&http.Cookie{Name: profileCookie, Value: family.Token})
		}
		response := httptest.NewRecorder()
		target.ServeHTTP(response, req)
		if response.Code != expected {
			t.Fatalf("%s %s %s: HTTP %d вместо %d: %s", role, method, endpoint, response.Code, expected, response.Body)
		}
		return response.Body.String()
	}
	read := func(role, endpoint string, v any) {
		t.Helper()
		if err := json.Unmarshal([]byte(request(role, http.MethodGet, endpoint, "", http.StatusOK)), v); err != nil {
			t.Fatal(err)
		}
	}

	folderID := source.StableKey(folder)
	labels := []sourceFolderSummary{{ID: folderID, Label: "Комиксы (1)"}, {ID: source.StableKey(twin), Label: "Комиксы (2)"}}
	for _, role := range []string{"guest", "family"} {
		listing := request(role, http.MethodGet, "/api/v1/sources", "", http.StatusOK)
		var response struct {
			Items []struct {
				ID      string                `json:"id"`
				Folders []sourceFolderSummary `json:"folders"`
			}
		}
		if err := json.Unmarshal([]byte(listing), &response); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range response.Items {
			if item.ID == hidden && role == "guest" {
				t.Fatal("семейный или закрытый источник попал в гостевой список")
			}
			found = found || item.ID == shared && reflect.DeepEqual(item.Folders, labels)
		}
		if !found || strings.Contains(listing, "private-") || strings.Contains(listing, "inpx_folders") {
			t.Fatalf("раскрыты пути или потерялись подпапки: %s", listing)
		}
	}
	var status service.SourceINPXView
	read("owner", "/api/v1/sources/"+shared+"/inpx", &status)
	if len(status.Folders) != 2 || status.Folders[0].Path != folder || status.Folders[0].Label != labels[0].Label || status.Folders[1].Label != labels[1].Label {
		t.Fatalf("состояние индексов использует другие подписи: %+v", status.Folders)
	}
	base := "/api/v1/books?source_id=" + shared + "&folder_id=" + folderID
	var page catalog.Page[catalog.Record]
	read("guest", base+"&q=Orbit&format=cbr&sort=title&limit=1", &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != firstID || page.Items[0].Key != "" || page.Items[0].Location != (source.Locator{}) {
		t.Fatalf("гостевой список включает соседние записи либо пути: %+v", page)
	}
	var preview struct {
		Items []catalog.Record `json:"items"`
	}
	read("guest", base+"&q=Orbit&format=cbr&sort=title&count=false&limit=1&offset=1", &preview)
	if len(preview.Items) != 1 || preview.Items[0].ID != catalog.ID(shared, archive.Key) || preview.Items[0].Location != (source.Locator{}) {
		t.Fatalf("пропала запись из ZIP или раскрыт путь: %+v", preview)
	}
	read("guest", base+"&q="+url.QueryEscape("Orbit Legends #1"), &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != firstID {
		t.Fatalf("поиск выпуска вышел за пределы текущей папки: %+v", page)
	}
	read("family", base+"&collection_id="+smart.ID+"&sort=title&limit=1", &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Items[0].ID != firstID || page.Items[0].State.Position.Fraction != .5 ||
		page.Items[0].Key != "" || page.Items[0].Location != (source.Locator{}) {
		t.Fatalf("подпапка, фильтр умной полки или позиция потерялись: %+v", page)
	}
	if err := app.Catalog.UpsertBatch(ctx, entries, 2); err != nil {
		t.Fatal(err)
	}
	read("family", base+"&collection_id="+smart.ID+"&sort=title&count=false&limit=1", &preview)
	if len(preview.Items) != 1 || preview.Items[0].ID != firstID || preview.Items[0].State.Position.Fraction != .5 || preview.Items[0].Location != (source.Locator{}) {
		t.Fatalf("повторный обход изменил запись или раскрыл путь: %+v", preview)
	}
	read("owner", base+"&index_deleted=true", &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != catalog.ID(shared, deleted.Key) {
		t.Fatalf("ограничение подпапки потеряло настройку исключённых книг: %+v", page)
	}
	for _, suffix := range []string{"?folder_id=" + folderID, "?source_id=" + shared + "&folder_id=../outside", "?source_id=" + shared + "&folder_id=", "?source_id=" + shared + "&source_id=" + hidden + "&folder_id=" + folderID, "?source_id=" + shared + "&folder_id=" + folderID + "&folder_id=" + folderID} {
		request("family", http.MethodGet, "/api/v1/books"+suffix, "", http.StatusBadRequest)
	}
	request("guest", http.MethodGet, "/api/v1/books?source_id="+hidden+"&folder_id="+folderID, "", http.StatusNotFound)
	request("family", http.MethodGet, "/api/v1/books?source_id="+shared+"&folder_id="+source.StableKey("missing"), "", http.StatusNotFound)
	savedQuery := url.Values{"source_id": {shared}, "folder_id": {folderID}}.Encode()
	request("family", http.MethodPost, "/api/v1/collections", `{"name":"Подпапка","query":"`+savedQuery+`"}`, http.StatusBadRequest)
	if err := app.SetSourceINPXWithFolders(ctx, shared, false, []string{twin}); err != nil {
		t.Fatal(err)
	}
	request("guest", http.MethodGet, base, "", http.StatusNotFound)
	request("family", http.MethodGet, base, "", http.StatusNotFound)
}
