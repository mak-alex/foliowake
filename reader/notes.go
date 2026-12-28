package reader

import (
	"context"
	"io"
	"libreshelf/book"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const (
	maxNoteRefs  = 128
	maxNote      = 8 << 10
	maxNotes     = 32 << 10
	maxNotesHTML = 4 << 20
)

// TextNote использует байты UTF-8 в тексте непустых блоков, соединённых переводом строки.
type TextNote struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Text  string `json:"text"`
}

type noteTarget struct {
	chapter int
	id      string
}

type noteRef struct {
	noteTarget
	start, end int
	explicit   bool
	marker     string
}

// Разрешаем только локальный идентификатор или номер главы в этом же документе.
func parseNoteTarget(href string, current, chapters int) (noteTarget, bool) {
	path, encoded, ok := strings.Cut(href, "#")
	if !ok || encoded == "" || len(encoded) > 768 {
		return noteTarget{}, false
	}
	if path != "" {
		index, found := strings.CutPrefix(path, "bookchapter://")
		if !found || len(index) > 10 || index == "" || strings.Trim(index, "0123456789") != "" {
			return noteTarget{}, false
		}
		n, err := strconv.Atoi(index)
		if err != nil || n >= chapters {
			return noteTarget{}, false
		}
		current = n
	}
	id, err := url.PathUnescape(encoded)
	if err != nil || len(id) > 256 || strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return noteTarget{}, false
	}
	return noteTarget{current, id}, true
}

func legacyNote(id, label string) bool {
	marker := strings.Trim(label, "[](){}")
	if marker == "" || len(marker) > 24 || strings.IndexFunc(marker, func(r rune) bool { return !unicode.IsNumber(r) && !strings.ContainsRune("*†‡", r) }) >= 0 {
		return false
	}
	id = strings.ToLower(strings.TrimLeft(id, "_"))
	for _, prefix := range []string{"note", "footnote", "endnote", "n_", "fn", "ftn"} {
		if suffix, found := strings.CutPrefix(id, prefix); found {
			suffix = strings.TrimLeft(suffix, "_-")
			return suffix == "" || (suffix[0] >= '0' && suffix[0] <= '9')
		}
	}
	return false
}

// Проходим только очищенную разметку. Для исходной главы ищем маркеры
// внутри блоков, для целевой читаем текст запрошенных якорей за один проход.
func walkNotes(ctx context.Context, markup string, current, count int, wanted map[string]int, emit func(string, string, []noteRef)) error {
	z := html.NewTokenizer(strings.NewReader(markup))
	var value strings.Builder
	var refs []noteRef
	var active noteRef
	var root string
	var space bool
	var depth, base int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() == io.EOF {
				return nil
			}
			return z.Err()
		}
		if kind == html.TextToken && root != "" {
			for _, r := range string(z.Text()) {
				if unicode.IsSpace(r) {
					space = value.Len() > 0
					continue
				}
				if space {
					value.WriteByte(' ')
					space = false
				}
				if active.id != "" && active.start < 0 {
					active.start = value.Len()
				}
				value.WriteRune(r)
			}
			continue
		}
		if kind != html.StartTagToken && kind != html.EndTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := z.Token()
		if kind == html.EndTagToken {
			if depth <= 0 {
				continue
			}
			depth--
			if root == "" {
				continue
			}
			if token.Data == "a" && active.id != "" {
				active.end = value.Len()
				if active.start >= 0 && active.start < active.end && active.end-active.start <= 128 && (active.explicit || legacyNote(active.id, value.String()[active.start:active.end])) {
					active.marker = value.String()[active.start:active.end]
					refs = append(refs, active)
				}
				active = noteRef{}
			}
			if depth == base {
				emit(root, value.String(), refs)
				root = ""
				continue
			}
			switch token.Data {
			case "p", "li", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "div", "td", "th":
				space = value.Len() > 0
			}
			continue
		}
		if kind == html.SelfClosingTagToken || token.Data == "img" || token.Data == "hr" || token.Data == "br" {
			if token.Data == "br" && root != "" {
				space = value.Len() > 0
			}
			continue
		}
		var id, href, role string
		for _, a := range token.Attr {
			switch a.Key {
			case "id":
				id = a.Val
			case "href":
				href = a.Val
			case "role":
				role = a.Val
			}
		}
		if _, ok := wanted[id]; ok && root == "" && id != "" {
			root, base = id, depth
			value.Reset()
			refs = refs[:0]
			space = false
			active = noteRef{}
		}
		depth++
		if current >= 0 && root != "" && token.Data == "a" && len(refs) < maxNoteRefs {
			if dest, ok := parseNoteTarget(href, current, count); ok {
				active = noteRef{noteTarget: dest, start: -1, explicit: role == "doc-noteref"}
			}
		}
	}
}

// ChapterNotes не открывает файлы и не делает запросов. Повторяющиеся
// ссылки на одну главу делят один разбор её HTML.
func ChapterNotes(ctx context.Context, doc *book.Document, index int) []TextNote {
	if index < 0 || index >= len(doc.Chapters) {
		return nil
	}
	src := doc.Chapters[index]
	if len(src.Blocks) > 4096 {
		return nil
	}
	budget := maxNotesHTML - len(src.HTML)
	if budget < 0 || !strings.Contains(src.HTML, "<a ") {
		return nil
	}
	offsets := make(map[string]int, len(src.Blocks))
	ids := make(map[string]int, len(src.Blocks))
	n := 0
	for i, b := range src.Blocks {
		text := strings.TrimSpace(b.Text)
		if text == "" {
			continue
		}
		if _, dup := ids[b.ID]; dup {
			return nil
		}
		ids[b.ID] = i
		offsets[b.ID] = n
		n += len(text) + 1
	}
	var refs []noteRef
	selected := map[int]map[string]int{}
	err := walkNotes(ctx, src.HTML, index, len(doc.Chapters), ids, func(id, text string, found []noteRef) {
		if len(found) == 0 || text != strings.TrimSpace(src.Blocks[ids[id]].Text) {
			return
		}
		for _, r := range found {
			if len(refs) >= maxNoteRefs {
				return
			}
			r.start += offsets[id]
			r.end += offsets[id]
			refs = append(refs, r)
			if selected[r.chapter] == nil {
				selected[r.chapter] = map[string]int{}
			}
			selected[r.chapter][r.id] = 1
		}
	})
	if err != nil {
		return nil
	}
	bodies := map[noteTarget]string{}
	for _, ref := range refs {
		chapter := ref.chapter
		wanted := selected[chapter]
		if wanted == nil {
			continue
		}
		delete(selected, chapter)
		markup := doc.Chapters[chapter].HTML
		if len(markup) > budget {
			continue
		}
		budget -= len(markup)
		err = walkNotes(ctx, markup, -1, 0, wanted, func(id, text string, _ []noteRef) {
			if text == "" || len(text) > maxNote {
				return
			}
			bodies[noteTarget{chapter, id}] = text
		})
		if err != nil {
			return nil
		}
	}
	remaining := maxNotes
	var notes []TextNote
	for _, r := range refs {
		text := bodies[r.noteTarget]
		if number, rest, ok := strings.Cut(text, " "); ok && strings.Trim(number, "[]") == strings.Trim(r.marker, "[]") {
			text = rest
		}
		if text == "" || len(text) > remaining {
			continue
		}
		notes = append(notes, TextNote{Start: r.start, End: r.end, Text: text})
		remaining -= len(text)
	}
	return notes
}
