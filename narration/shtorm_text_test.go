package narration

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestShtormWordsNormalizesChapterAndKeepsOnlyRelevantEntries(t *testing.T) {
	const sentence = "Елка, ЁЖ, ЗАМОК, слово, за́мок и лес. GPU, shadow, 2042 и 12,5."
	root := t.TempDir()
	writeShtormTestDictionary(t, root, "yo_words.json.gz", `{"\u0435лка":"ёлка","еж":"ёж","все":"всё"}`)
	writeShtormTestDictionary(t, root, "omographs.json.gz", "{\n \"замок\": [\"з+амок\",\"зам+ок\"]\n}")
	writeShtormTestDictionary(t, root, "accents.json.gz", `{"замок":"з+амок","лес":"л+ес","слово":"сл+ово","молоко":"молок+о","сорок":"с+орок"}`)

	words, err := LoadShtormWords(t.Context(), root, []string{sentence})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Ёлка, ЁЖ, ЗАМОК, сло́во, за́мок и лес. джи пи ю, шадов, две тысячи со́рок два и двенадцать целых пять десятых."}
	if got := words.Fragments(sentence); !reflect.DeepEqual(got, want) {
		t.Fatalf("результат нормализации %q, ожидалось %q", got, want)
	}
	if got := words.Fragments("молоко и все"); !reflect.DeepEqual(got, []string{"молоко и все"}) {
		t.Fatalf("сохранены произношения вне главы: %q", got)
	}
}

func TestShtormFragmentsRespectLimitAndKeepStressAttached(t *testing.T) {
	words := &ShtormWords{}
	first := strings.Repeat("а", 72) + "!"
	text := first + " " + strings.Repeat("слово ", 30)
	fragments := words.Fragments(text)
	if fragments[0] != first || strings.Join(fragments, " ") != strings.Join(strings.Fields(text), " ") {
		t.Fatalf("фраза разделена не по границе предложения: %q", fragments)
	}
	text = strings.Repeat("а", 165) + "́" + strings.Repeat("б", 10)
	fragments = words.Fragments(text)
	if len(fragments) != 2 || !strings.HasPrefix(fragments[1], "а́") || strings.Join(fragments, "") != text {
		t.Fatalf("ударение отделено от первой гласной: %q", fragments)
	}
	for _, fragment := range fragments {
		if utf8.RuneCountInString(fragment) > shtormPhraseLimit {
			t.Fatalf("фрагмент превышает ограничение: %q", fragment)
		}
	}
}

func TestLoadShtormWordsChecksCancellationAndInvalidDictionary(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LoadShtormWords(ctx, root, []string{"молоко"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("при отмене получено %v", err)
	}
	writeShtormTestDictionary(t, root, "yo_words.json.gz", `{"молоко":"`)
	if _, err := LoadShtormWords(t.Context(), root, []string{"молоко"}); err == nil {
		t.Fatal("принят оборванный словарь")
	}
}

func writeShtormTestDictionary(t *testing.T, dir, name, data string) {
	t.Helper()
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	gzipFile := gzip.NewWriter(file)
	_, err = gzipFile.Write([]byte(data))
	if err = errors.Join(err, gzipFile.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestShtormDictionaryDoesNotChooseAmbiguousYoGlobally(t *testing.T) {
	root := t.TempDir()
	const sample = "Все готовы. Все готово. Всем спасибо. Во всем. Всё ясно."
	writeShtormTestDictionary(t, root, "yo_words.json.gz", `{"все":"всё","всем":"всём","всё":"все"}`)
	writeShtormTestDictionary(t, root, "omographs.json.gz", `{}`)
	writeShtormTestDictionary(t, root, "accents.json.gz", `{}`)
	words, err := LoadShtormWords(t.Context(), root, []string{sample})
	if err != nil {
		t.Fatal(err)
	}
	if got := words.Fragments(sample); !reflect.DeepEqual(got, []string{"Все готовы. Всё готово. Всем спасибо. Во всём. Всё ясно."}) {
		t.Fatalf("не сохранён выбор ё по контексту: %q", got)
	}
}
