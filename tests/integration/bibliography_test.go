package integration

import (
	"database/sql"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/source"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPBibliographyDirectoriesAndSeriesOrder(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "books")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	publications := map[string]book.Metadata{
		"chapter2.txt":    {Title: "Вторая книга", Authors: []string{"Пётр Север", "Мира Волна"}, Language: "ru", Series: "Дороги ветра", SeriesIndex: 2},
		"chapter15.txt":   {Title: "Первая с половиной", Authors: []string{"Пётр Север"}, Language: "ru", Series: "Дороги ветра", SeriesIndex: 1.5},
		"appendix.txt":    {Title: "Дополнение", Authors: []string{"Пётр Север"}, Language: "ru", Series: "Дороги ветра"},
		"translation.txt": {Title: "Вторая книга", Authors: []string{"Пётр Север"}, Language: "en", Series: "Дороги ветра", SeriesIndex: 1.75},
		"other.txt":       {Title: "Вторая книга", Authors: []string{"Петр Север"}, Language: "ru", Series: "Дороги ветра", SeriesIndex: 1.75},
	}
	for name := range publications {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("Текст настоящей книги"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Join(root, "data")
	app := newApp(t, dataDir)
	scanSource(t, app, source.Definition{Kind: "files", ID: "books", Enabled: true, Path: folder})
	handler := httpapi.New(app)
	id := func(name string) string { return catalog.ID("books", "file:"+name) }
	for name, metadata := range publications {
		var record catalog.Record
		decodeResponse(t, apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id(name)+"/metadata", metadata), &record)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, migrationErr := db.Exec(`DROP TRIGGER IF EXISTS books_authors_ai;
		DROP TRIGGER IF EXISTS books_authors_au;
		DROP TABLE IF EXISTS book_author_memberships;
		DROP TABLE IF EXISTS bibliography_authors_fts;
		DROP TABLE IF EXISTS bibliography_authors;
		DELETE FROM catalog_meta WHERE key='bibliography-v1';`)
	if closeErr := db.Close(); migrationErr != nil || closeErr != nil {
		t.Fatalf("подготовка прежней схемы: %v; %v", migrationErr, closeErr)
	}
	app = newApp(t, dataDir)
	handler = httpapi.New(app)
	request := func(path string, values url.Values, out any) {
		t.Helper()
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/"+path+"?"+values.Encode(), nil), out)
	}
	type author struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	var authors catalog.Page[author]
	request("authors", url.Values{"q": {"север"}, "limit": {"1"}}, &authors)
	if authors.Total != 2 || len(authors.Items) != 1 || authors.Items[0] != (author{"Петр Север", 1}) {
		t.Fatalf("первая страница авторов после миграции: %+v", authors)
	}
	request("authors", url.Values{"q": {"север"}, "limit": {"1"}, "offset": {"1"}}, &authors)
	if authors.Total != 2 || len(authors.Items) != 1 || authors.Items[0] != (author{"Пётр Север", 4}) {
		t.Fatalf("вторая страница авторов: %+v", authors)
	}
	var books catalog.Page[catalog.Record]
	request("books", url.Values{"author": {"Мира Волна"}}, &books)
	if books.Total != 1 || len(books.Items) != 1 || books.Items[0].ID != id("chapter2.txt") {
		t.Fatalf("точная выборка по соавтору: %+v", books)
	}
	request("books", url.Values{"author": {"Пётр Север"}}, &books)
	if books.Total != 4 {
		t.Fatalf("точный фильтр объединил варианты имени: %+v", books)
	}
	type series struct {
		Name     string `json:"name"`
		Author   string `json:"author"`
		Language string `json:"language"`
		Count    int    `json:"count"`
	}
	var groups catalog.Page[series]
	request("series", url.Values{"q": {"дороги"}, "author": {"Пётр Север"}}, &groups)
	if groups.Total != 2 || len(groups.Items) != 2 || groups.Items[1] != (series{"Дороги ветра", "Пётр Север", "ru", 3}) {
		t.Fatalf("серия смешала языки и одноимённых авторов: %+v", groups)
	}
	filters := url.Values{"series": {"Дороги ветра"}, "series_author": {"Пётр Север"}, "series_language": {"ru"}, "sort": {"series"}}
	request("books", filters, &books)
	if books.Total != 3 || len(books.Items) != 3 || books.Items[0].ID != id("chapter15.txt") || books.Items[1].ID != id("chapter2.txt") || books.Items[2].ID != id("appendix.txt") {
		t.Fatalf("неверный библиографический порядок: %+v", books)
	}
	filters.Set("q", "Вторая")
	request("books", filters, &books)
	if books.Total != 1 || len(books.Items) != 1 || books.Items[0].ID != id("chapter2.txt") {
		t.Fatalf("поиск по названию вышел за пределы серии: %+v", books)
	}
	var next struct {
		Book *catalog.Record `json:"next"`
	}
	request("books/"+id("chapter15.txt")+"/series/next", nil, &next)
	if next.Book == nil || next.Book.ID != id("chapter2.txt") {
		t.Fatalf("следующая книга взята из другой серии или языка: %+v", next.Book)
	}
	request("books/"+id("appendix.txt")+"/series/next", nil, &next)
	if next.Book != nil {
		t.Fatalf("следующая книга появилась после конца серии: %+v", next.Book)
	}
	changed := publications["chapter2.txt"]
	changed.Authors = []string{"Пётр Север", "Ева Волна"}
	var record catalog.Record
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, "/api/v1/books/"+id("chapter2.txt")+"/metadata", changed), &record)
	request("books", url.Values{"author": {"Мира Волна"}}, &books)
	if books.Total != 0 {
		t.Fatalf("устаревшее имя осталось связано с книгой: %+v", books)
	}
	request("authors", url.Values{"q": {"волна"}}, &authors)
	if authors.Total != 1 || len(authors.Items) != 1 || authors.Items[0] != (author{"Ева Волна", 1}) {
		t.Fatalf("принятое имя не отображается в каталоге авторов: %+v", authors)
	}
}
