package reader

import (
	"context"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/fb2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChapterNotesFB2(t *testing.T) {
	name := filepath.Join(t.TempDir(), "book.fb2")
	data := `<FictionBook xmlns:l="http://www.w3.org/1999/xlink"><body><section><title><p>Зима</p></title>
 <p>В лесу  снег <a type="note" l:href="#аз"><sup>[1]</sup></a> и снег<a l:href="#note2">2</a>.</p>
 <p>Снова <a type="note" l:href="#аз">[1]</a> и <a l:href="#главное">далее</a>.</p>
 <p id="главное">Основной текст</p>
 </section></body>
 <body name="notes"><section id="аз"><title><p>1</p></title><p>Ёлка &amp; снег.</p><p>Продолжение.</p></section>
 <section id="note2"><title><p>2</p></title><p>Вторая.</p></section></body></FictionBook>`
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := fb2.New(format.Options{}).Open(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, b := range doc.Chapters[0].Blocks {
		blocks = append(blocks, b.Text)
	}
	text := strings.Join(blocks, "\n")
	refs := ChapterNotes(t.Context(), doc, 0)
	if len(refs) != 3 {
		t.Fatalf("ожидалось 3 ссылки, получено %d: %#v", len(refs), refs)
	}
	if text[refs[0].Start:refs[0].End] != "[1]" || text[refs[1].Start:refs[1].End] != "2" || text[refs[2].Start:refs[2].End] != "[1]" || refs[0].Text != "Ёлка & снег. Продолжение." || refs[1].Text != "Вторая." || refs[2].Text != refs[0].Text {
		t.Fatal(refs)
	}
	c, cancel := context.WithCancel(t.Context())
	cancel()
	if len(ChapterNotes(c, doc, 0)) != 0 {
		t.Fatal("Отмена чтения проигнорирована")
	}
}

func TestChapterNotesRejectsUnrelatedLinksAndBounds(t *testing.T) {
	for _, href := range []string{"https://example.org/#fn1", "bookchapter://1@host#fn1", "bookchapter://1/../#fn1", "bookchapter://-1#n", "bookchapter://2#fn", "bookchapter://1?src#fn", "#bad%xx"} {
		if _, ok := parseNoteTarget(href, 0, 2); ok {
			t.Fatal(href)
		}
	}
	markup := `<p id="b">` + strings.Repeat(`<a href="#fn1">1</a>`, maxNoteRefs+1) + `</p><p id="fn1">Слово</p>`
	doc := &book.Document{Chapters: []book.Chapter{{HTML: markup, Blocks: []book.Block{{ID: "b", Text: strings.Repeat("1", maxNoteRefs+1)}}}}}
	if len(ChapterNotes(t.Context(), doc, 0)) != maxNoteRefs {
		t.Fatal("Нарушен предел количества ссылок")
	}
	doc.Chapters[0].HTML = strings.Replace(markup, "Слово", strings.Repeat("ю", maxNote/2), 1)
	if len(ChapterNotes(t.Context(), doc, 0)) != maxNotes/maxNote {
		t.Fatal("Нарушен общий предел текста")
	}
	doc.Chapters[0].HTML = strings.Replace(markup, "Слово", strings.Repeat("ю", maxNote/2+1), 1)
	if len(ChapterNotes(t.Context(), doc, 0)) != 0 {
		t.Fatal("Нарушен предел текста примечания")
	}
}
