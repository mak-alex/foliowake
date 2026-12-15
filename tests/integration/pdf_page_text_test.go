package integration

import (
	"context"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/httpapi"
	"libreshelf/reader"
	"libreshelf/service"
	"libreshelf/source"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPDFPageTextMatchesCanonicalPositionAndKeepsPNG(t *testing.T) {
	for _, command := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip("для проверки требуется Poppler: " + command)
		}
	}
	root := t.TempDir()
	path := filepath.Join(root, "text.pdf")
	if err := os.WriteFile(path, corpusPDF(true), 0600); err != nil {
		t.Fatal(err)
	}
	for _, available := range []bool{true, false} {
		name := "extractor_unavailable"
		if available {
			name = "poppler"
		}
		t.Run(name, func(t *testing.T) {
			profile := t.TempDir()
			if !available {
				settings, err := config.Open(filepath.Join(profile, "settings.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err := settings.Update(func(c *config.Config) error {
					c.PDF.TextCommand = filepath.Join(profile, "unavailable-pdftotext")
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			app := newApp(t, profile)
			scanSource(t, app, source.Definition{ID: "pdf", Kind: "files", Enabled: true, Path: path})
			handler := httpapi.New(app)
			var session service.ReadingSession
			decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/books/"+catalog.ID("pdf", "file:text.pdf")+"/open", nil), &session)
			base := "/api/v1/reader/" + session.ID
			type word struct {
				Text   string  `json:"text"`
				XMin   float64 `json:"x_min"`
				YMin   float64 `json:"y_min"`
				XMax   float64 `json:"x_max"`
				YMax   float64 `json:"y_max"`
				Block  *int    `json:"block"`
				Offset *int    `json:"offset"`
			}
			type layer struct {
				Page    int      `json:"page"`
				Chapter int      `json:"chapter"`
				Width   float64  `json:"width"`
				Height  float64  `json:"height"`
				Words   []word   `json:"words"`
				Blocks  []string `json:"blocks"`
				Reason  string   `json:"reason"`
			}
			var first, second layer
			decodeResponse(t, apiRequest(t, handler, http.MethodGet, base+"/pages/1/text", nil), &first)
			decodeResponse(t, apiRequest(t, handler, http.MethodGet, base+"/pages/2/text", nil), &second)
			if first.Page != 1 || first.Chapter != 0 || first.Words == nil || len(first.Words) != 0 || len(first.Blocks) != 0 || second.Page != 2 || second.Chapter != 1 {
				t.Fatalf("неверные физические страницы или текст скана: %+v, %+v", first, second)
			}
			if available {
				if first.Width != 300 || first.Height != 300 || second.Width != 300 || second.Height != 300 || len(second.Words) != 4 {
					t.Fatalf("неверный размер страницы или число слов: %+v, %+v", first, second)
				}
				for _, w := range second.Words {
					if !(w.XMin >= 0 && w.XMin < w.XMax && w.XMax <= second.Width && w.YMin >= 0 && w.YMin < w.YMax && w.YMax <= second.Height) {
						t.Fatalf("координаты вне страницы: %+v", w)
					}
				}
				if got := second.Words[0]; got.Text != "On" || math.Abs(got.XMin-40) > 0.1 || got.YMin < 45 || got.YMax > 70 {
					t.Fatalf("координаты начала строки не соответствуют PDF: %+v", got)
				}
				var chapter book.Chapter
				decodeResponse(t, apiRequest(t, handler, http.MethodGet, base+"/chapters/1", nil), &chapter)
				got := second.Words[3]
				if got.Text != "Riverstone." || got.Block == nil || *got.Block != 0 || got.Offset == nil || *got.Offset != 13 || len(second.Blocks) != 1 || len(chapter.Blocks) != 1 || second.Blocks[0] != chapter.Blocks[0].Text || string([]rune(second.Blocks[0])[*got.Offset:]) != got.Text {
					t.Fatalf("слово не связано с канонической позицией заметок: %+v, %+v", second, chapter)
				}
			} else if second.Words == nil || len(second.Words) != 0 || len(second.Blocks) != 0 || second.Reason == "" {
				t.Fatalf("сбой извлечения текста не обработан: %+v", second)
			}
			for _, page := range []string{"1", "2"} {
				res := apiRequest(t, handler, http.MethodGet, base+"/pages/"+page+"?dpi=72", nil)
				cfg, err := png.DecodeConfig(res.Body)
				if res.Code != http.StatusOK || err != nil || cfg.Width != 300 || cfg.Height != 300 {
					t.Fatalf("PNG страницы %s: HTTP %d, %+v, %v", page, res.Code, cfg, err)
				}
			}
			for _, page := range []string{"0", "3", "invalid"} {
				if res := apiRequest(t, handler, http.MethodGet, base+"/pages/"+page+"/text", nil); res.Code != http.StatusBadRequest {
					t.Fatalf("недопустимый номер страницы %s принят: HTTP %d", page, res.Code)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "http://localhost"+base+"/pages/2/text", nil)
			r.RemoteAddr = "127.0.0.1:12345"
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != 499 {
				t.Fatalf("отмена запроса выдана за отсутствие текста: HTTP %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestPDFRegionNotePreservesPhysicalPageAndVersion(t *testing.T) {
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("для проверки требуется Poppler")
	}
	app := newApp(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "scanned.pdf")
	if err := os.WriteFile(path, corpusPDF(false), 0600); err != nil {
		t.Fatal(err)
	}
	scanSource(t, app, source.Definition{ID: "scan", Kind: "files", Enabled: true, Path: path})
	handler := httpapi.New(app)
	base := "/api/v1/books/" + catalog.ID("scan", "file:scanned.pdf")
	var session service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/open", nil), &session)
	position := book.Position{ContentID: session.ContentID, Page: 2, Chapter: 1, Fraction: 1,
		Region: book.PageRegion{X: .25, Y: .1, Width: .5, Height: .4}}
	for _, invalid := range []book.Position{
		{ContentID: session.ContentID, Page: 2, Chapter: 0, Region: position.Region},
		{ContentID: session.ContentID, Page: 2, Chapter: 1, Region: book.PageRegion{X: .75, Width: .5, Height: .3}},
	} {
		response := apiRequest(t, handler, http.MethodPost, base+"/annotations", catalog.Annotation{Kind: "note", Position: invalid})
		if response.Code != http.StatusBadRequest {
			t.Fatalf("некорректная область PDF принята: %+v, HTTP %d", invalid, response.Code)
		}
	}
	var note catalog.Annotation
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, base+"/annotations", catalog.Annotation{Kind: "note", Position: position, Text: "Пометка"}), &note)
	if note.Position != position {
		t.Fatalf("исходные координаты изменились: %+v", note.Position)
	}
	path = "/api/v1/annotations/" + note.ID
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, path, map[string]string{"text": "Уточнённая пометка"}), &note)
	if note.Position != position || note.Text != "Уточнённая пометка" {
		t.Fatalf("редактирование потеряло область: %+v", note)
	}
	card := book.ReviewCard{Question: "Что на схеме?", Answer: "Маяк"}
	baseRevision := note.UpdatedAt
	patch := map[string]any{"review": card, "updated_at_base": baseRevision}
	decodeResponse(t, apiRequest(t, handler, http.MethodPatch, path, patch), &note)
	if note.Review == nil || *note.Review != card || note.Position != position {
		t.Fatalf("карточка потеряла область PDF: %+v", note)
	}
	if response := apiRequest(t, handler, http.MethodPatch, path, patch); response.Code != http.StatusConflict {
		t.Fatalf("устаревшая правка карточки принята: HTTP %d", response.Code)
	}
	locate := func(want string, anchor book.Position) {
		t.Helper()
		var located reader.AnnotationLocation
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/reader/"+session.ID+"/locate", anchor), &located)
		if located.Status != want || located.Position != anchor {
			t.Fatalf("поиск области: %+v, нужен %s", located, want)
		}
	}
	locate("exact", position)
	stale := position
	stale.ContentID = "предыдущая версия"
	locate("unresolved", stale)
	if response := apiRequest(t, handler, http.MethodPatch, path+"/position", book.Position{ContentID: session.ContentID}); response.Code != http.StatusBadRequest {
		t.Fatalf("подмена области текстовой привязкой: HTTP %d", response.Code)
	}
}
