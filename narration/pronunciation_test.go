package narration

import (
	"reflect"
	"strings"
	"testing"

	"libreshelf/book"
)

func TestPronunciationScopesPreserveSourceAndUseSameStressOnDevice(t *testing.T) {
	content := "sha256:" + strings.Repeat("a", 64)
	rules := []book.Pronunciation{
		{Word: "замок", Spoken: "замо́к", ContentID: content},
		{Word: "замок", Spoken: "за́мок"},
		{Word: "елка", Spoken: "ёлка"},
	}
	if err := book.ValidatePronunciations(rules); err != nil {
		t.Fatal(err)
	}
	passage := Passage{Text: "ЗАМОК, Замок, за́мок, елка.", ContentID: content, Pronunciations: rules}
	want := "ЗАМО́К, Замо́к, замо́к, ёлка."
	if got := narrationPlan(passage, "ru"); len(got) != 1 || got[0].Text != want {
		t.Fatalf("desktop: %+v", got)
	}
	words := &ShtormWords{pronunciations: map[string]string{"замок": "за́мок"}}
	if got := words.Fragments(WithPronunciation(passage.Text, content, rules)); !reflect.DeepEqual(got, []string{"ЗАМО́К, Замо́к, замо́к, ёлка."}) {
		t.Fatalf("Android: %q", got)
	}
	if got := WithPronunciation("Замок и ёлка. замок3", "", rules); got != "За́мок и ёлка. замок3" {
		t.Fatalf("общий словарь: %q", got)
	}
	if got := narrationPlan(passage, "en"); got[0].Text != passage.Text {
		t.Fatalf("изменена неподдерживаемая озвучка: %+v", got)
	}
}

func TestPronunciationRejectsTextChangesAndAmbiguousRules(t *testing.T) {
	for _, rules := range [][]book.Pronunciation{
		{{Word: "замок", Spoken: "друго́е сло́во"}},
		{{Word: "замок", Spoken: "зам́ок"}},
		{{Word: "замок", Spoken: "за́мо́к"}},
		{{Word: "замок", Spoken: "за́мок", ContentID: "other"}},
		{{Word: "замок", Spoken: "за́мок"}, {Word: "замок", Spoken: "замо́к"}},
	} {
		if book.ValidatePronunciations(rules) == nil {
			t.Fatalf("приняты некорректные поправки: %+v", rules)
		}
	}
}
