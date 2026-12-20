package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/narration"
	"net/http"
	"strings"
	"unicode"
)

type narrationRange struct {
	Chapter int    `json:"chapter"`
	Block   int    `json:"block"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Voice   string `json:"voice"`
}

func (h *handler) narrationVoices(w http.ResponseWriter, r *http.Request) {
	respond(w, map[string][]narration.Voice{"voices": h.app.Narration.Voices()})
}

func (h *handler) synthesizeNarration(w http.ResponseWriter, r *http.Request) {
	session, err := h.readerSession(r)
	if err != nil {
		narrationError(w, http.StatusNotFound, "reader_not_found", "сессия чтения завершена; откройте книгу повторно")
		return
	}
	var fragment narrationRange
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fragment); err != nil || decoder.Decode(new(any)) != io.EOF {
		failure(w, errors.New("укажите фрагмент книги и голос озвучивания"))
		return
	}
	text, err := fragment.text(session.Document)
	if err != nil {
		failure(w, err)
		return
	}
	passage := fragment.context(session.Document, text)
	passage.ContentID = session.Document.ContentID
	if catalog.ProfileID(r.Context()) == "" {
		passage.Pronunciations = h.app.Config().Reader.Pronunciations
	} else {
		settings, err := h.app.Catalog.ProfileSettings(r.Context())
		if err != nil {
			failure(w, err)
			return
		}
		passage.Pronunciations = settings.Reader.Pronunciations
	}
	audio, contentType, err := h.app.Narration.Synthesize(r.Context(), fragment.Voice, passage, strings.Contains(r.Header.Get("Accept"), "audio/ogg"))
	switch {
	case errors.Is(err, narration.ErrUnavailable):
		narrationError(w, http.StatusServiceUnavailable, "narration_unavailable", err.Error())
	case errors.Is(err, narration.ErrBusy):
		narrationError(w, http.StatusTooManyRequests, "narration_busy", err.Error())
	case errors.Is(err, narration.ErrSynthesis):
		narrationError(w, http.StatusUnprocessableEntity, "narration_failed", err.Error())
	case err != nil:
		failure(w, err)
	default:
		w.Header().Set("Content-Type", contentType)
		if key := narration.ContextPronunciationKey(passage); key != "" {
			for _, voice := range h.app.Narration.Voices() {
				if voice.ID == fragment.Voice || fragment.Voice == "" {
					if voice.Language == "ru" {
						w.Header().Set(narration.ContextPronunciationHeader, key)
					}
					break
				}
			}
		}
		w.Header().Set("Vary", "Accept")
		_, _ = w.Write(audio)
	}
}

func (fragment narrationRange) context(document *book.Document, text string) narration.Passage {
	blocks := document.Chapters[fragment.Chapter].Blocks
	block := []rune(blocks[fragment.Block].Text)
	start, end := fragment.Start, fragment.End
	for start < end && unicode.IsSpace(block[start]) {
		start++
	}
	for end > start && unicode.IsSpace(block[end-1]) {
		end--
	}
	passage := narration.Passage{Text: text, Before: string(block[max(0, start-120):start]), After: string(block[end:min(len(block), end+120)])}
	passage.ParagraphEnd = strings.TrimSpace(passage.After) == "" && end+120 >= len(block)
	if passage.ParagraphEnd && fragment.Block+1 < len(blocks) {
		next := []rune(blocks[fragment.Block+1].Text)
		passage.After = "\n" + string(next[:min(120, len(next))])
	}
	if strings.TrimSpace(passage.Before) == "" && fragment.Block > 0 {
		previous := []rune(blocks[fragment.Block-1].Text)
		passage.Before = string(previous[max(0, len(previous)-120):]) + "\n"
	}
	return passage
}

func narrationError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}

func (fragment narrationRange) text(document *book.Document) (string, error) {
	if document.Capabilities.FixedLayout || !document.Capabilities.Text {
		return "", errors.New("озвучивание недоступно для этого формата")
	}
	if fragment.Chapter < 0 || fragment.Chapter >= len(document.Chapters) {
		return "", errors.New("глава отсутствует")
	}
	blocks := document.Chapters[fragment.Chapter].Blocks
	if fragment.Block < 0 || fragment.Block >= len(blocks) {
		return "", errors.New("текстовый блок отсутствует")
	}
	text := blocks[fragment.Block].Text
	if fragment.Start < 0 || fragment.End <= fragment.Start || fragment.End > len(text) || fragment.End-fragment.Start > narration.MaxCharacters {
		return "", errors.New("недопустимый диапазон фразы")
	}
	offset, start := 0, 0
	for index := range text {
		if offset == fragment.Start {
			start = index
		}
		if offset == fragment.End {
			return strings.TrimSpace(text[start:index]), nil
		}
		offset++
	}
	if offset != fragment.End {
		return "", errors.New("недопустимый диапазон фразы")
	}
	return strings.TrimSpace(text[start:]), nil
}
