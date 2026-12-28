package httpapi

import (
	"encoding/json"
	"libreshelf/book"
	"libreshelf/reader"
	"net/http"
)

// После штатной проверки сессии отдаём только текст без HTML и ресурсов.
// Если примечания не вмещаются, сохраняем основную главу целиком.
func textChapter(w http.ResponseWriter, r *http.Request, doc *book.Document, index int) {
	const limit = 512 << 10
	ch := doc.Chapters[index]
	out := struct {
		ID     string            `json:"id"`
		Title  string            `json:"title"`
		Blocks []book.Block      `json:"blocks"`
		Notes  []reader.TextNote `json:"notes"`
	}{ch.ID, ch.Title, ch.Blocks, []reader.TextNote{}}
	total := len(ch.Title) + len(ch.ID)
	if len(ch.Blocks) <= 4096 {
		for _, block := range ch.Blocks {
			total += len(block.Text) + len(block.ID) + len(block.Kind)
		}
	}
	if len(ch.Blocks) > 4096 || total > limit {
		http.Error(w, "Слишком большая глава", http.StatusRequestEntityTooLarge)
		return
	}
	if notes := reader.ChapterNotes(r.Context(), doc, index); len(notes) > 0 {
		out.Notes = notes
	}
	if r.Context().Err() != nil {
		return
	}
	data, err := json.Marshal(out)
	if len(data) > limit && len(out.Notes) > 0 {
		out.Notes = []reader.TextNote{}
		data, err = json.Marshal(out)
	}
	if err != nil {
		failure(w, err)
		return
	}
	if len(data) > limit {
		http.Error(w, "Слишком большая глава", http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}
