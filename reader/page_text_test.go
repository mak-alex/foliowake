package reader

import (
	"libreshelf/book"
	"testing"
)

func TestPageTextAnchorsAvoidAmbiguousWordsInDifferentOrder(t *testing.T) {
	blocks := []book.Block{{Text: "Слово\tёж слово"}, {Text: "руна слово"}}
	words := []book.PageTextWord{{Text: "руна"}, {Text: "слово"}, {Text: "ёж"}, {Text: "Слово"}, {Text: "слово"}}
	got := anchorPageWords(words, blocks)
	if len(got) != 2 || got[0] != blocks[0].Text || got[1] != blocks[1].Text {
		t.Fatalf("канонические пробелы и текст искажены: %q", got)
	}
	for _, check := range []struct{ index, block, offset int }{{0, 1, 0}, {2, 0, 6}, {3, 0, 0}} {
		word := words[check.index]
		if word.Block == nil || *word.Block != check.block || word.Offset == nil || *word.Offset != check.offset {
			t.Fatalf("неверное смещение в рунах для %q: %+v", word.Text, word)
		}
	}
	for _, i := range []int{1, 4} {
		if words[i].Block != nil || words[i].Offset != nil {
			t.Fatalf("назначено неоднозначное смещение для %q: %+v", words[i].Text, words[i])
		}
	}
}
