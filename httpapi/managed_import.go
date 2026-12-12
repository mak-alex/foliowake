package httpapi

import (
	"errors"
	"io"
	"net/http"

	"libreshelf/service"
)

func (h *handler) importBooks(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<30)
	upload, err := r.MultipartReader()
	if err != nil {
		failure(w, err)
		return
	}
	fromAndroid := r.Header.Get("X-LibreShelf-Client") == "android"
	anchors := r.Header.Values("X-Foliowake-Anchor-Equivalence")
	epubAnchors := len(anchors) == 1 && anchors[0] == service.EPUBCreatorOrderEquivalence
	items := []service.ImportedBook{}
	problems := []string{}
	for count := 0; ; {
		part, err := upload.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			problems = append(problems, err.Error())
			break
		}
		name := part.FileName()
		if part.FormName() != "files" || name == "" {
			part.Close()
			continue
		}
		if count == 200 {
			problems = append(problems, "за один импорт допускается не более 200 книг")
			break
		}
		count++
		var item service.ImportedBook
		if fromAndroid {
			item, err = h.app.ImportBookForSync(r.Context(), name, part, epubAnchors)
		} else {
			item, err = h.app.ImportBook(r.Context(), name, part)
		}
		part.Close()
		if err != nil {
			problems = append(problems, name+": "+err.Error())
		} else {
			items = append(items, item)
		}
		if r.Context().Err() != nil {
			return
		}
	}
	if len(items) == 0 && len(problems) == 0 {
		failure(w, errors.New("книги не переданы"))
		return
	}
	respond(w, map[string]any{"items": items, "problems": problems})
}

func (h *handler) importCover(w http.ResponseWriter, r *http.Request) {
	limit := int64(h.app.Config().Storage.MaxResourceMB) << 20
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		failure(w, err)
		return
	}
	value, err := h.app.SetManualCover(r.Context(), r.PathValue("id"), data)
	result(w, value, err)
}
