package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/httpapi"
	"libreshelf/jobs"
	"libreshelf/reader"
	"libreshelf/service"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPDFOCRReindexesMixedPDFAndFindsPhysicalPage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("тестовый Tesseract запускается через локальный shell")
	}
	for _, command := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(command); err != nil {
			t.Skip("для проверки требуется Poppler: " + command)
		}
	}
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	const recognizer = `#!/bin/sh
case "$1" in
  --list-langs) printf 'List of available languages (2):\neng\nrus\n'; exit 0 ;;
  --version) printf 'tesseract 5.5-test\n'; exit 0 ;;
esac
[ "$1:$2:$3:$5" = "stdin:stdout:-l:tsv" ] || exit 2
cat >/dev/null
printf 'level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n'
case "$4" in
  rus+eng)
    printf '5\t1\t1\t1\t1\t1\t40\t50\t32\t18\t98.0\tМАЯК\n'
    ;;
  rus)
    printf '5\t1\t1\t1\t1\t1\t40\t50\t65\t18\t98.0\tСЕВЕРНЫЙ\n'
    printf '5\t1\t1\t1\t1\t2\t120\t50\t32\t18\t98.0\tМАЯК\n'
    ;;
  eng)
    printf '5\t1\t1\t1\t1\t1\t40\t50\t65\t18\t98.0\tСЕВЕРНЫЙ\n'
    printf '5\t1\t1\t1\t1\t2\t120\t50\t32\t18\t98.0\tМАЯК\n'
    printf '5\t1\t1\t1\t1\t3\t180\t50\t32\t18\t98.0\tМАЯК\n'
    ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(tools, "tesseract"), []byte(recognizer), 0700); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, t.TempDir())
	handler := httpapi.New(app)
	raw := corpusPDF(true)
	record, err := app.ImportBook(t.Context(), "mixed-ocr.pdf", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var index jobs.Snapshot
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/text-index", service.TextIndexSelection{BookIDs: []string{record.ID}}), &index)
	if done := awaitJob(t, app, index); done.State != "completed" {
		t.Fatal(done)
	}
	var session service.ReadingSession
	path := "/api/v1/books/" + record.ID
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/open", nil), &session)
	params := "?content_id=" + url.QueryEscape(session.ContentID)
	search := func(word string, ocr bool) []reader.Hit {
		var response struct{ Items []reader.Hit }
		path := "/api/v1/reader/" + session.ID + "/search?q=" + url.QueryEscape(word)
		if ocr {
			path += "&ocr=true"
		}
		decodeResponse(t, apiRequest(t, handler, http.MethodGet, path, nil), &response)
		return response.Items
	}
	if got := search("МАЯК", true); len(got) != 0 {
		t.Fatalf("до OCR на скане найден текст: %+v", got)
	}
	var status service.PDFOCRStatus
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, path+"/ocr"+params, nil), &status)
	if status.Ready || !slices.Contains(status.Languages, "ru") || !slices.Contains(status.Languages, "en") ||
		!slices.Contains(status.Languages, "ru+en") {
		t.Fatalf("состояние до OCR: %+v", status)
	}
	recognize := func(language string) {
		t.Helper()
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/ocr", map[string]string{
			"language": language, "content_id": session.ContentID,
		}), &status)
		if status.Job == nil {
			t.Fatal("задание OCR не запущено")
		}
		if done := awaitJob(t, app, *status.Job); done.State != "completed" || done.Processed != 2 || done.Total != 2 {
			t.Fatal(done)
		}
	}
	recognize("ru+en")
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, path+"/ocr"+params, nil), &status)
	if !status.Ready {
		t.Fatal("готовое распознавание не показано")
	}
	if hits := search("МАЯК", false); len(hits) != 0 {
		t.Fatalf("режим встроенного текста вернул OCR: %+v", hits)
	}
	hits := search("МАЯК", true)
	if len(hits) != 1 || hits[0].Chapter != 0 {
		t.Fatalf("неверная физическая страница результата: %+v", hits)
	}
	if embedded := search("Riverstone", true); len(embedded) != 1 || embedded[0].Chapter != 1 {
		t.Fatalf("встроенный текст потерян или продублирован: %+v", embedded)
	}
	var layer book.PageText
	layerPath := "/api/v1/reader/" + session.ID + "/pages/1/text"
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, layerPath, nil), &layer)
	if len(layer.Words) != 0 {
		t.Fatalf("встроенный слой смешался с OCR: %+v", layer)
	}
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, layerPath+"?ocr=true", nil), &layer)
	if len(layer.Words) != 1 || layer.Words[0].Text != "МАЯК" || layer.Words[0].Offset == nil || *layer.Words[0].Offset != hits[0].Offset {
		t.Fatalf("координаты слова не совпали с выдачей: %+v", layer)
	}
	var indexed catalog.Page[textHit]
	decodeResponse(t, apiRequest(t, handler, http.MethodGet, "/api/v1/text-search?q="+url.QueryEscape("МАЯК"), nil), &indexed)
	if indexed.Total != 1 || indexed.Items[0].Position.Page != 1 || indexed.Items[0].Position.ContentID != session.ContentID {
		t.Fatalf("неверная ссылка каталога на OCR: %+v", indexed)
	}
	var reopened service.ReadingSession
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/open", nil), &reopened)
	if !reopened.OCRReady || reopened.ContentID != session.ContentID {
		t.Fatalf("повторное открытие потеряло OCR: %+v", reopened)
	}
	anchor := book.Position{ContentID: session.ContentID, Page: 1, Chapter: 0, Block: hits[0].Block, Offset: hits[0].Offset, Quote: "МАЯК"}
	var note catalog.Annotation
	decodeResponse(t, apiRequest(t, handler, http.MethodPost, path+"/annotations", catalog.Annotation{Kind: "highlight", Position: anchor}), &note)
	export := func(status int) {
		t.Helper()
		resp := apiRequest(t, handler, http.MethodPost, "/api/v1/reader/"+session.ID+"/annotations/pdf", map[string][]string{"ids": {note.ID}})
		if resp.Code != status {
			t.Fatalf("экспорт распознанной цитаты: HTTP %d вместо %d, %s", resp.Code, status, resp.Body)
		}
		if status == http.StatusOK && (!bytes.HasPrefix(resp.Body.Bytes(), raw) || resp.Header().Get("Content-Type") != "application/pdf") {
			t.Fatal("распознанная цитата не экспортирована в отдельную копию")
		}
		if status != http.StatusOK && resp.Header().Get("Content-Disposition") != "" {
			t.Fatal("устаревшая цитата создала выдачу PDF")
		}
	}
	locate := func(expected string, offset int) {
		t.Helper()
		var found reader.AnnotationLocation
		decodeResponse(t, apiRequest(t, handler, http.MethodPost, "/api/v1/reader/"+session.ID+"/locate", anchor), &found)
		if found.Status != expected || found.Position.ContentID != anchor.ContentID || found.Position.Page != 1 || found.Position.Offset != offset {
			t.Fatalf("привязка OCR: %+v, ожидается %s на смещении %d", found, expected, offset)
		}
	}
	locate("exact", anchor.Offset)
	export(http.StatusOK)
	recognize("ru")
	locate("reattached", 9)
	export(http.StatusBadRequest)
	recognize("en")
	locate("unresolved", anchor.Offset)
	original := apiRequest(t, handler, http.MethodGet, path+"/download", nil)
	if original.Code != http.StatusOK || !bytes.Equal(raw, original.Body.Bytes()) {
		t.Fatalf("исходный PDF был изменён или недоступен: HTTP %d", original.Code)
	}
}

func TestPDFOCRReservesOneJobAcrossProfiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("тестовый Tesseract запускается через локальный shell")
	}
	tools := t.TempDir()
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(tools, "tesseract"), []byte("#!/bin/sh\nprintf 'rus\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, t.TempDir())
	owner := t.Context()
	member := catalog.WithProfile(owner, strings.Repeat("a", 32))
	add := func(ctx context.Context, name string, data []byte) (string, string) {
		t.Helper()
		value, err := app.ImportBook(ctx, name, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return value.ID, fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	}
	firstBook, firstHash := add(owner, "shared.pdf", corpusPDF(true))
	secondBook, secondHash := add(member, "member.pdf", corpusPDF(false))
	for range app.Config().Indexing.Workers {
		if _, err := app.Jobs.Submit("fixture", "Ожидание", "", func(ctx context.Context, _ *jobs.Progress) error {
			<-ctx.Done()
			return ctx.Err()
		}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := app.StartPDFOCR(owner, firstBook, firstHash, "ru")
	if err != nil || first.Job == nil || first.Job.State != "queued" {
		t.Fatalf("первое задание: %+v, %v", first, err)
	}
	if err := app.Jobs.Control(first.Job.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	repeated, err := app.StartPDFOCR(owner, firstBook, firstHash, "ru")
	if err != nil || repeated.Job == nil || repeated.Job.ID != first.Job.ID || repeated.Job.State != "paused" {
		t.Fatalf("повтор потерял исходное задание: %+v, %v", repeated, err)
	}
	if other, err := app.StartPDFOCR(member, secondBook, secondHash, "ru"); err == nil || other.Job != nil || strings.Contains(err.Error(), first.Job.ID) {
		t.Fatalf("второе задание заняло очередь или получило чужой идентификатор: %+v, %v", other, err)
	}
	if other, err := app.CancelPDFOCR(member, firstBook, firstHash); err != nil || other.Job != nil {
		t.Fatalf("другой профиль получил чужое задание: %+v, %v", other, err)
	}
	if cancelled, err := app.CancelPDFOCR(owner, firstBook, firstHash); err != nil || cancelled.Job == nil || cancelled.Job.State != "cancelled" {
		t.Fatalf("отмена не освободила очередь: %+v, %v", cancelled, err)
	}
	if second, err := app.StartPDFOCR(member, secondBook, secondHash, "ru"); err != nil || second.Job == nil || second.Job.State != "queued" {
		t.Fatalf("повтор после освобождения очереди: %+v, %v", second, err)
	}
}
