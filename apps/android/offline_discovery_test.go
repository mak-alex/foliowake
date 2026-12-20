package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/config"
)

func TestAndroidDiscoveryUsesReadableBooksInActiveDeviceProfile(t *testing.T) {
	dir := t.TempDir()
	device, err := openLocalLibrary(dir, "local", false)
	if err != nil {
		t.Fatal(err)
	}
	unclaimed := discoveryFixture("7", "Before enrollment", "en", "detective", "", 0)
	unclaimed.Record.DeviceBook, unclaimed.ImportName = true, "before.txt"
	storeDiscoveryFixture(t, device, unclaimed, true)
	claimed := discoveryFixture("8", "Another profile", "en", "detective", "", 0)
	claimed.Record.DeviceBook, claimed.ImportTarget = true, "another-profile"
	storeDiscoveryFixture(t, device, claimed, true)
	device.reader.Close()

	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(unavailable.Close)
	origin, err := url.Parse(unavailable.URL)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newOfflineSession(t.Context(), pairing{origin: origin, accountID: "device-profile", device: true}, unavailable.Client(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	request := func(path string, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, s.androidOrigin()+path, nil)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), out) != nil {
			t.Fatalf("%s: HTTP %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	var page localDirectoryPage[localDiscoveryItem]
	request("/android/discovery?lane=genres&language=en", &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Book.ID != unclaimed.Record.ID || page.Items[0].Book.RemoteID != "" {
		t.Fatalf("до синхронизации виден неверный набор книг: %+v", page.Items)
	}

	started := discoveryFixture("a", "Прочитанный том", "ru", "science", "Начатая серия", 2)
	started.Record.State = recordState{Status: "reading", Position: book.Position{Fraction: .25}, UpdatedAt: 5}
	third := discoveryFixture("b", "Том 3 на устройстве", "ru", "science", "Начатая серия", 3)
	third.Record.DeviceBook, third.ImportTarget, third.RemoteID = true, s.local.profileKey, strings.Repeat("c", 32)
	duplicate := discoveryFixture("c", "Том 3 с сервера", "ru", "science", "Начатая серия", 3)
	fourth := discoveryFixture("d", "Том 4", "ru", "science", "Начатая серия", 4)
	missing := discoveryFixture("e", "Отсутствующий том", "ru", "science", "Начатая серия", 5)
	newSecond := discoveryFixture("f", "Вторая книга", "ru", "other", "Новая серия", 2)
	newFirst := discoveryFixture("1", "Первая книга", "ru", "other", "Новая серия", 1)
	for _, item := range []localBook{started, third, duplicate, fourth, newSecond, newFirst} {
		storeDiscoveryFixture(t, s.local, item, true)
	}
	storeDiscoveryFixture(t, s.local, missing, false)

	request("/android/discovery?lane=genres&language=ru&language=en&seed=fixture", &page)
	if page.Total != 5 || len(page.Items) != 5 || page.Items[0].Genre != "science" {
		t.Fatalf("не учтены язык, история и сохранённые файлы: %+v", page)
	}
	var nextPage localDirectoryPage[localDiscoveryItem]
	request("/android/discovery?lane=genres&language=ru&language=en&seed=fixture&offset=2&limit=2", &nextPage)
	if nextPage.Total != page.Total || nextPage.Offset != 2 || nextPage.Limit != 2 || len(nextPage.Items) != 2 ||
		nextPage.Items[0].Book.ID != page.Items[2].Book.ID || nextPage.Items[1].Book.ID != page.Items[3].Book.ID {
		t.Fatalf("нарушен порядок последовательных страниц: %+v", nextPage)
	}
	request("/android/discovery?lane=next", &page)
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("продолжение серии не найдено: %+v", page)
	}
	volumes := page.Items[0].Books
	if len(volumes) != 2 || volumes[0].ID != third.Record.ID || volumes[1].ID != fourth.Record.ID ||
		page.Items[0].Book.ID != third.Record.ID || volumes[0].RemoteID != third.RemoteID ||
		slices.ContainsFunc(volumes, func(book localDiscoveryBook) bool { return !book.Downloaded || book.Availability != "present" }) {
		t.Fatalf("дубликат или нарушен порядок томов: %+v", volumes)
	}
	request("/android/discovery?lane=series", &page)
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Book.ID != newFirst.Record.ID {
		t.Fatalf("серия рекомендована без первого сохранённого тома: %+v", page.Items)
	}
	var order localDirectoryPage[localRecord]
	request("/android/series/order?series="+url.QueryEscape("Новая серия"), &order)
	if order.Total != 2 || len(order.Items) != 2 || order.Items[0].ID != newFirst.Record.ID {
		t.Fatalf("недоступен локальный порядок серии: %+v", order)
	}
	request("/android/discovery?lane=genres&availability=missing", &page)
	if page.Total != 0 || len(page.Items) != 0 || page.Items == nil {
		t.Fatalf("локальные файлы попали в список недоступных: %+v", page)
	}
}

func discoveryFixture(hex, title, language, genre, series string, volume float64) localBook {
	return localBook{Record: localRecord{
		ID: strings.Repeat(hex, 32), Format: "txt", Availability: "unknown", State: recordState{Status: "unread"},
		Metadata: book.Metadata{Title: title, Authors: []string{"Автор"}, Language: language, Genres: []string{genre},
			Series: series, SeriesIndex: volume, Description: "Аннотация"},
	}}
}

func storeDiscoveryFixture(t *testing.T, library *localLibrary, item localBook, present bool) {
	t.Helper()
	const text = "Книга для проверки рекомендаций."
	item.Bytes = int64(len(text))
	if present {
		if _, err := atomicOfflineFile(library.bookDir(item.Record), localBookName(item.Record.ID, item.Record.Format),
			strings.NewReader(text), item.Bytes); err != nil {
			t.Fatal(err)
		}
	}
	library.mu.Lock()
	defer library.mu.Unlock()
	if err := library.setLocked(item.Record.ID, item); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineSettingsSchemaIncludesAllGenreLanguages(t *testing.T) {
	s, err := newOfflineSession(t.Context(), pairing{}, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/api/v1/settings/schema", nil))
	var schema struct {
		GenreLabels       map[string]string            `json:"genre_labels"`
		GenreTranslations map[string]map[string]string `json:"genre_translations"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &schema) != nil {
		t.Fatalf("offline schema HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(schema.GenreLabels, config.GenreLabels()) || !reflect.DeepEqual(schema.GenreTranslations, config.GenreLabelTranslations()) {
		t.Fatal("offline genre dictionary differs from the shared config dictionary")
	}
}

func TestOfflineSettingsValidationKeepsRawAndLocalizedDiagnostics(t *testing.T) {
	s, err := newOfflineSession(t.Context(), pairing{}, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	settings := config.Default()
	settings.Reader.FontSize = 100
	settings.Reader.Pronunciations = []book.Pronunciation{{Word: "invalid"}}
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, s.androidOrigin()+"/api/v1/settings", bytes.NewReader(data)))
	var body map[string]string
	if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("HTTP %d %s", rec.Code, rec.Body)
	}
	for field, want := range map[string]string{"code": "invalid_request", "error": "укажите одно русское слово и тот же вариант с ударением или буквой ё; размер шрифта: 12–48", "error_en": "Enter a single Russian word and the same word with stress or the letter ё; Font size: 12–48", "error_kk": "Бір орыс сөзін және сол сөздің екпін қойылған немесе ё әрпі бар нұсқасын көрсетіңіз; Қаріп өлшемі: 12–48"} {
		if body[field] != want {
			t.Fatalf("%s: %q, want %q", field, body[field], want)
		}
	}
	if s.local.preferences.Snapshot().Reader.FontSize != config.Default().Reader.FontSize {
		t.Fatal("invalid settings persisted")
	}
}
