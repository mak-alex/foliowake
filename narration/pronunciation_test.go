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

func TestRussianContextUsesNeighborsWithoutChangingExplicitOrUserPronunciation(t *testing.T) {
	cases := []struct {
		passage Passage
		want    string
	}{
		{Passage{Text: "всем.", Before: "Они договорились обо "}, "всём."},
		{Passage{Text: "Все", After: " готово."}, "Всё"},
		{Passage{Text: "Всем спасибо.", Before: "Говорили обо. "}, "Всем спасибо."},
		{Passage{Text: "Всем спасибо.", Before: "Говорили обо\n"}, "Всем спасибо."},
		{Passage{Text: "Во\nвсем спасибо."}, "Во всем спасибо."},
		{Passage{Text: "Всем спасибо.", Before: "Со "}, "Всем спасибо."},
		{Passage{Text: "Все́ готово."}, "Все́ готово."},
		{Passage{Text: "Всё готовы."}, "Всё готовы."},
		{Passage{Text: "Все готово.", Pronunciations: []book.Pronunciation{{Word: "все", Spoken: "все́"}}}, "Все́ готово."},
		{Passage{Text: "Всё готово.", Pronunciations: []book.Pronunciation{{Word: "всё", Spoken: "все"}}}, "Все готово."},
		{Passage{Text: "При всем этом.", Pronunciations: []book.Pronunciation{{Word: "всем", Spoken: "все́м"}}}, "При все́м этом."},
		{Passage{Text: "Все новые книги."}, "Все новые книги."},
		{Passage{Text: "Мы все устали."}, "Мы все устали."},
		{Passage{Text: "Все ли готовы?"}, "Все ли готовы?"},
		{Passage{Text: "Все ещё живы."}, "Все ещё живы."},
		{Passage{Text: "Со всем согласен."}, "Со всем согласен."},
		{Passage{Text: "За всем этим."}, "За всем этим."},
		{Passage{Text: "На всем протяжении."}, "На всём протяжении."},
	}
	const mixed = "Xвсе готово, все2 готово, все хорошо работают."
	if got := ContextPronunciation(Passage{Text: mixed}); got != mixed {
		t.Errorf("изменены границы слов: %q", got)
	}
	for _, tc := range cases {
		plan := narrationPlan(tc.passage, "ru")
		if len(plan) != 1 || plan[0].Text != tc.want {
			t.Errorf("server %q: %+v, want %q", tc.passage.Text, plan, tc.want)
		}
		if got := (&ShtormWords{}).PassageFragments(tc.passage); len(got) != 1 || got[0] != tc.want {
			t.Errorf("device %q: %q, want %q", tc.passage.Text, got, tc.want)
		}
	}
}
