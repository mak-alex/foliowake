package pdf

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"

	"libreshelf/book"
)

func TestOutlineUsesPhysicalPages(t *testing.T) {
	data, err := os.ReadFile("testdata/outline.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want := []book.TOCEntry{
		{Title: "Intro", Chapter: 0},
		{Title: "Вложенный раздел", Chapter: 2, Level: 1},
		{Title: "Review", Chapter: 1},
	}
	file := bytes.NewReader(data)
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if got := ReadOutline(t.Context(), file, 3); !slices.Equal(got, want) {
		t.Fatalf("оглавление с собственными метками страниц: %+v", got)
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"без оглавления", "/Outlines 10 0 R", "                "},
		{"отсутствующий корень оглавления", "/Outlines 10 0 R", "/Outlines 99 0 R"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := bytes.Replace(data, []byte(tc.old), []byte(tc.replacement), 1)
			if got := ReadOutline(t.Context(), bytes.NewReader(changed), 3); len(got) != 0 {
				t.Fatalf("ожидалась панель страниц: %+v", got)
			}
		})
	}
	t.Run("цикл в оглавлении", func(t *testing.T) {
		changed := bytes.Replace(data, []byte("/Next 13 0 R"), []byte("/Next 11 0 R"), 1)
		if got := ReadOutline(t.Context(), bytes.NewReader(changed), 3); !slices.Equal(got, want[:2]) {
			t.Fatalf("ожидались только корректные пункты до цикла: %+v", got)
		}
	})
	t.Run("заголовок группы без ссылки", func(t *testing.T) {
		target := "/Dest [3 0 R /Fit]"
		changed := bytes.Replace(data, []byte(target), bytes.Repeat([]byte{' '}, len(target)), 1)
		groups := slices.Clone(want)
		groups[0].Chapter = want[1].Chapter
		groups[0].Group = true
		if got := ReadOutline(t.Context(), bytes.NewReader(changed), 3); !slices.Equal(got, groups) {
			t.Fatalf("дочерний пункт без ссылки у родителя: %+v", got)
		}
	})
	t.Run("отсутствующая именованная цель", func(t *testing.T) {
		changed := bytes.Replace(data, []byte("(chapter-three)"), []byte("(missing-three)"), 1)
		if got := ReadOutline(t.Context(), bytes.NewReader(changed), 3); !slices.Equal(got, []book.TOCEntry{want[0], want[2]}) {
			t.Fatalf("неверная цель изменила рабочие пункты: %+v", got)
		}
	})
	t.Run("числовая ссылка внутри документа", func(t *testing.T) {
		changed := bytes.Replace(data, []byte("[4 0 R /Fit]"), []byte("[2     /Fit]"), 1)
		if got := ReadOutline(t.Context(), bytes.NewReader(changed), 3); !slices.Equal(got, want[:2]) {
			t.Fatalf("локальная цель должна ссылаться на объект страницы: %+v", got)
		}
	})
}
