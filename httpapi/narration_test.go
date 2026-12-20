package httpapi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"libreshelf/book"
	"libreshelf/narration"
	"libreshelf/service"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestNarrationRangeUsesUnicodeCoordinates(t *testing.T) {
	document := &book.Document{Capabilities: book.Capabilities{Text: true}, Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: "🙂 Море!"}}},
	}}
	text, err := (narrationRange{Start: 2, End: 7}).text(document)
	if err != nil || text != "Море!" {
		t.Fatalf("неверный фрагмент %q, %v", text, err)
	}
	for _, fragment := range []narrationRange{{Start: 0, End: 8}, {Chapter: 1, End: 1}, {Block: 1, End: 1}, {Start: -1, End: 1}} {
		if _, err := fragment.text(document); err == nil {
			t.Fatalf("диапазон вне книги допущен: %+v", fragment)
		}
	}
	document.Capabilities.FixedLayout = true
	if _, err := (narrationRange{End: 1}).text(document); err == nil {
		t.Fatal("страница с фиксированной вёрсткой допущена к озвучиванию")
	}
}

func TestNarrationSynthesizesImportedBook(t *testing.T) {
	runtime := os.Getenv("LIBRESHELF_NARRATION_TEST_DIR")
	if runtime == "" {
		t.Skip("для проверки реальной модели нужен LIBRESHELF_NARRATION_TEST_DIR")
	}
	t.Setenv("LIBRESHELF_NARRATION_DIR", runtime)
	app, err := service.New(t.Context(), service.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	api := NewLoopback(app)
	request := func(method, path string, input string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, "http://127.0.0.1/api/v1"+path, strings.NewReader(input))
		r.RemoteAddr = "127.0.0.1:54321"
		r.Header.Set("X-LibreShelf-Client", "test")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	voices := request(http.MethodGet, "/narration/voices", "")
	var available struct{ Voices []narration.Voice }
	if err := json.Unmarshal(voices.Body.Bytes(), &available); err != nil || voices.Code != 200 || len(available.Voices) < 2 {
		t.Fatalf("нет установленных голосов: HTTP %d, %s (%v)", voices.Code, voices.Body, err)
	}
	seen := map[string]bool{}
	for _, voice := range available.Voices {
		key := voice.Model + " / " + voice.Language
		if seen[key] {
			continue
		}
		seen[key] = true
		t.Run(key, func(t *testing.T) {
			text := "Все готово. В соседнем саду зацвели яблони, а над рекой уже поднимался туман."
			if voice.Language == "en" {
				text = "The sea whispered against the shore as morning light spread over the silent harbor."
			}
			entry, err := app.ImportBook(t.Context(), "Рассвет.txt", strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			opened, err := app.OpenBook(t.Context(), entry.ID)
			if err != nil {
				t.Fatal(err)
			}
			path := "/reader/" + opened.ID + "/narration"
			input, _ := json.Marshal(narrationRange{End: len([]rune(text)), Voice: voice.ID})
			clip := request(http.MethodPost, path, string(input))
			data := clip.Body.Bytes()
			if clip.Code != 200 || clip.Header().Get("Content-Type") != "audio/wav" || len(data) < 24000 ||
				!bytes.HasPrefix(data, []byte("RIFF")) || string(data[8:12]) != "WAVE" || binary.LittleEndian.Uint32(data[24:28]) != 24000 {
				t.Fatalf("не получена настоящая фонограмма: HTTP %d, %d байт, MIME %s", clip.Code, len(data), clip.Header().Get("Content-Type"))
			}
			if voice.Language == "ru" {
				want := narration.ContextPronunciationKey(narration.Passage{Text: text})
				if want == "" || clip.Header().Get(narration.ContextPronunciationHeader) != want {
					t.Fatalf("не подтверждён контекст озвучки: %q", clip.Header().Get(narration.ContextPronunciationHeader))
				}
			}
			input, _ = json.Marshal(narrationRange{End: len([]rune(text)), Voice: "unknown:voice"})
			if denied := request(http.MethodPost, path, string(input)); denied.Code != 400 {
				t.Fatalf("произвольный голос допущен: HTTP %d", denied.Code)
			}
		})
	}
}

func TestNarrationRangeKeepsYoContextAcrossSplitButNotParagraphs(t *testing.T) {
	doc := &book.Document{Capabilities: book.Capabilities{Text: true}, Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: "Обо всем."}, {Text: "Обо"}, {Text: "Всем спасибо."}, {Text: "Все готово."}}},
	}}
	for _, tc := range []struct {
		fragment        narrationRange
		visible, spoken string
	}{
		{narrationRange{Start: 3, End: 9}, "всем.", "всём."},
		{narrationRange{Block: 2, Start: 0, End: 12}, "Всем спасибо", "Всем спасибо"},
		{narrationRange{Block: 3, Start: 0, End: 4}, "Все", "Всё"},
	} {
		text, err := tc.fragment.text(doc)
		if err != nil || text != tc.visible {
			t.Fatalf("изменён исходный текст: %q, %v", text, err)
		}
		if got := narration.ContextPronunciation(tc.fragment.context(doc, text)); got != tc.spoken {
			t.Errorf("неверное произношение %q: %q, ожидалось %q", tc.visible, got, tc.spoken)
		}
	}
}
