package fantlab_test

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/metadata/fantlab"
)

func TestRussianStoryAndVerifiedContainingEdition(t *testing.T) {
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 32, 48))); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/search-works":
			if r.URL.Query().Get("q") != "Перемена освещения" {
				t.Errorf("запрос не сохранил название: %v", r.URL.Query())
			}
			_, _ = w.Write([]byte(`[
				{"work_id":9,"rusname":"Перемена освещения","all_autor_rusname":"Другой автор"},
				{"work_id":"63170","rusname":"В ином свете","name":"Cambio de luces","altname":"Перемена освещения","all_autor_rusname":"Хулио Кортасар"}
			]`))
		case "/work/63170":
			_, _ = w.Write([]byte(`{"work_id":63170,"work_name":"В ином свете","work_name_orig":"Cambio de luces","work_name_alts":["Перемена освещения"],"authors":[{"name":"Хулио Кортасар","name_orig":"Julio Cortázar"}],"work_description":"Описание <b>рассказа</b>.","lang_code":"es"}`))
		case "/search-editions":
			if r.URL.Query().Get("q") != "535200113X" {
				t.Errorf("кириллический символ ISBN не нормализован: %v", r.URL.Query())
			}
			_, _ = w.Write([]byte(`[{"edition_id":17947,"name":"Чудесные занятия","isbn":"5-352-00113-X"}]`))
		case "/edition/17947/extended":
			_, _ = w.Write([]byte(`{"edition_id":17947,"edition_name":"Чудесные занятия","isbns":["5-352-00113-X"],"description":"Описание всего сборника.","image":"/images/editions/big/17947?r=1","content":["Хулио Кортасар. <a href=\"/work63170\">Перемена освещения</a>, стр. 411."]}`))
		case "/images/editions/big/17947":
			_, _ = w.Write(cover.Bytes())
		default:
			t.Errorf("лишний запрос: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	provider := fantlab.New(fantlab.Options{BaseURL: server.URL, SiteURL: server.URL, Interval: time.Millisecond})
	items, err := provider.Search(t.Context(), book.Metadata{Title: "Перемена освещения", Authors: []string{"Кортасар Хулио"}, ISBN: "5-352-00113-Х", Language: "ru"})
	if err != nil || len(items) != 2 || calls.Load() != 4 {
		t.Fatalf("не подтверждены произведение и сборник: %d, запросов %d, %v", len(items), calls.Load(), err)
	}
	if work := items[0]; work.Kind != "work" || work.Metadata.Title != "Перемена освещения" || work.Metadata.Description != "Описание рассказа." || work.Metadata.Language != "" || work.CoverURL != "" {
		t.Fatalf("предложение произведения не выделено корректно: %+v", work)
	}
	edition := items[1]
	if edition.Kind != "collection" || edition.Metadata.Title != "Чудесные занятия" || edition.Metadata.Description != "" || edition.CoverURL == "" || edition.ExactISBN {
		t.Fatalf("сборник принят за книгу или рассказ: %+v", edition)
	}
	data, mime, err := provider.Cover(t.Context(), edition)
	if err != nil || mime != "image/png" || !bytes.Equal(data, cover.Bytes()) {
		t.Fatalf("обложка подтверждённого сборника не загружена: %s, %v", mime, err)
	}
}
