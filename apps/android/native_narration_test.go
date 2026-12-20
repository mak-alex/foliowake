package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"libreshelf-android/internal/narrationandroid"
	"libreshelf/book"
	"libreshelf/narration"
	"libreshelf/reader"
)

func TestAndroidNativeNarrationProbeRequiresLocalReader(t *testing.T) {
	s, err := newOfflineSession(t.Context(), pairing{}, nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	for path, available := range map[string]string{"/android/narration": "true", "/android/narration?session=remote-reader": "false"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+path, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"available":`+available) {
			t.Fatalf("%s: HTTP %d, %s", path, w.Code, w.Body.String())
		}
	}
}

func TestNativePhrasesPreserveUnicodeOffsets(t *testing.T) {
	long := strings.Repeat("слово ", 91)
	doc := &book.Document{ContentID: "book-version", Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: "«Первый 😀». Следующая фраза!"}, {Text: "—"}}},
		{Blocks: []book.Block{{Text: long}}},
	}}
	first, ok := nextNativePhrase(doc, book.Position{Offset: 3})
	if !ok || first.text != "«Первый 😀»." || first.position.Offset != 0 {
		t.Fatalf("ошибка привязки первой фразы: %+v", first)
	}
	second, ok := nextNativePhrase(doc, book.Position{Offset: first.end})
	if !ok || second.text != "Следующая фраза!" || second.position.Offset != len([]rune(first.text))+1 {
		t.Fatalf("ошибка позиции Unicode: %+v", second)
	}
	third, ok := nextNativePhrase(doc, book.Position{Offset: second.end})
	if !ok || third.position.Chapter != 1 || len([]rune(third.text)) > 320 || third.position.ContentID != doc.ContentID {
		t.Fatalf("длинный блок не разбит при переходе главы: %+v", third)
	}
	last, ok := nextNativePhrase(doc, book.Position{Chapter: 1, Offset: third.end})
	if !ok || last.position.Offset != third.end+1 || last.end != len([]rune(long))-1 {
		t.Fatalf("длинный блок потерял границу при продолжении: %+v", last)
	}
}

func TestNativeShtormCanonicalSpellingKeepsReaderOffsets(t *testing.T) {
	const (
		prefix  = "Вступление. "
		visible = "Фе\u0308дор видел за\u0341мок."
		spoken  = "Фёдор видел за́мок."
	)
	doc := &book.Document{ContentID: "canonical-spelling", Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: prefix + visible}}},
	}}
	start := len([]rune(prefix))
	phrase, ok := nextNativePhrase(doc, book.Position{Offset: start})
	if !ok || phrase.position.ContentID != doc.ContentID || phrase.position.Offset != start ||
		phrase.end != start+len([]rune(visible)) || phrase.text != visible || phrase.position.Quote != visible {
		t.Fatalf("озвучивание получило неверный исходный диапазон: %+v", phrase)
	}
	if got := (&narration.ShtormWords{}).Fragments(phrase.text); len(got) != 1 || got[0] != spoken {
		t.Fatalf("текст для офлайн-движка: %q, ожидалось %q", got, spoken)
	}
}

func TestAndroidNarrationPersistsOnlyStartedPhrases(t *testing.T) {
	const id = "aabbccdd11223344556677889900aaaa"
	l, err := openLocalLibrary(t.TempDir(), "test", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.reader.Close)
	if err := l.setLocked(id, localBook{Record: localRecord{ID: id}}); err != nil {
		t.Fatal(err)
	}
	doc := &book.Document{ContentID: "version-a", Chapters: []book.Chapter{{Title: "Глава", Blocks: []book.Block{{Text: "Первая. Вторая."}}}}}
	first, _ := nextNativePhrase(doc, book.Position{})
	second, _ := nextNativePhrase(doc, book.Position{Offset: first.end})
	p := &nativePlayback{s: &readerSession{local: l}, id: "speaker", ctx: context.Background(), doc: doc,
		request: nativeNarrationRequest{BookID: id}, state: nativeNarrationState{Active: true},
		clips: map[int]nativeClip{1: {phrase: first}, 2: {phrase: second}}}
	p.update(narrationandroid.State{ID: "speaker", Seq: 1, Wanted: true, Loading: true})
	p.update(narrationandroid.State{ID: "closed", Seq: 1, Playing: true})
	if got, _ := l.get(id); got.Record.State.Position != (book.Position{}) {
		t.Fatalf("буферизация изменила место чтения: %+v", got.Record.State.Position)
	}
	p.update(narrationandroid.State{ID: "speaker", Seq: 1, Audible: 1, Revision: 2, Wanted: true, Playing: true})
	p.update(narrationandroid.State{ID: "speaker", Seq: 2, Audible: 2, Revision: 4})
	p.update(narrationandroid.State{ID: "speaker", Seq: 1, Audible: 1, Revision: 3, Wanted: true, Playing: true})
	if p.snapshot().Playing {
		t.Fatal("запоздалое событие запустило остановленный плеер")
	}
	if got, _ := l.get(id); got.Record.State.Position != second.position || !got.Pending || p.snapshot().Phrase != second.text {
		t.Fatalf("фраза не сохранилась для синхронизации: %+v", got)
	}
	settings := l.preferences.Snapshot()
	settings.Reader.RememberPosition = false
	if err := l.preferences.Replace(settings); err != nil {
		t.Fatal(err)
	}
	if err := p.save(first.position); err != nil {
		t.Fatal(err)
	}
	if got, _ := l.get(id); got.Record.State.Position != second.position {
		t.Fatal("отключённое запоминание изменило место чтения")
	}
}

func TestAndroidPreparedOpusSurvivesRestartAndUsesCanonicalPosition(t *testing.T) {
	root := t.TempDir()
	s, err := newOfflineSession(t.Context(), pairing{}, nil, root)
	if err != nil {
		t.Fatal(err)
	}
	const id = "aabbccdd11223344556677889900bbbb"
	content := []byte("Первый отрывок. Вторая фраза остаётся неполной.")
	record := localRecord{ID: id, Format: "txt", DeviceBook: true, Metadata: book.Metadata{Title: "Проверка"}}
	if _, err := atomicOfflineFile(s.local.bookDir(record), localBookName(id, record.Format), bytes.NewReader(content), 4096); err != nil {
		t.Fatal(err)
	}
	s.local.mu.Lock()
	err = s.local.setLocked(id, localBook{Record: record, Bytes: int64(len(content))})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	open := func(client *readerSession) (*reader.Session, string) {
		t.Helper()
		path := client.androidOrigin() + "/api/v1/books/" + id + "/open"
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		request.Header.Set("X-LibreShelf-Client", "android")
		response := httptest.NewRecorder()
		client.ServeHTTP(response, request)
		var session struct{ ID string }
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &session) != nil {
			t.Fatalf("Книга не открылась: HTTP %d %s", response.Code, response.Body)
		}
		opened, err := client.local.reader.Get(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return opened, session.ID
	}
	opened, _ := open(s)
	voice := nativeNarrationVoice{ID: "test-russian", Label: "Диктор", Language: "ru", Model: "Тест"}
	first, _ := nextNativePhrase(opened.Document, book.Position{})
	audio := append([]byte{'O', 'g', 'g', 'S'}, bytes.Repeat([]byte{0}, 24)...)
	audio = append(audio, []byte("OpusHead")...)
	if err := s.local.saveNativeAudio(t.Context(), voice, first, audio); err != nil {
		t.Fatal(err)
	}
	s.close()

	s, err = newOfflineSession(t.Context(), pairing{}, nil, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	opened, sessionID := open(s)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, s.androidOrigin()+"/android/narration?chapter=0&session="+sessionID, nil))
	var state nativeNarrationState
	if json.Unmarshal(w.Body.Bytes(), &state) != nil || !state.Available || state.CanPrepare || len(state.Voices) != 1 || state.Voices[0] != voice {
		t.Fatalf("Состояние сохранённой озвучки: HTTP %d %s", w.Code, w.Body)
	}
	inside, _ := nextNativePhrase(opened.Document, book.Position{Offset: 6})
	if inside.position != first.position {
		t.Fatalf("Якорь внутри фразы не восстановился: %+v", inside)
	}
	stage := t.TempDir()
	path, err := s.nativeAudio(t.Context(), sessionID, voice, inside, stage)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, audio) {
		t.Fatalf("Сохранённый фрагмент недоступен: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.nativeAudio(t.Context(), sessionID, voice, inside, stage); err != nil {
		t.Fatalf("Удаление файла очереди затронуло постоянную копию: %v", err)
	}
	second, _ := nextNativePhrase(opened.Document, book.Position{Offset: first.end})
	if _, err := s.nativeAudio(t.Context(), sessionID, voice, second, stage); !errors.Is(err, errOfflineNarrationMissing) {
		t.Fatalf("Пропуск сохранённого диапазона не обнаружен: %v", err)
	}
	otherProfile, err := openLocalLibrary(root, "isolated-profile", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(otherProfile.reader.Close)
	if _, found := otherProfile.cachedNativeAudio(voice.ID, first, stage); found {
		t.Fatal("озвучка сохранилась за пределами своего профиля")
	}
	if _, found := s.local.cachedNativeAudio("другой-голос", first, stage); found {
		t.Fatal("использован звук другого голоса")
	}
	first.position.ContentID = "иная-редакция"
	if _, found := s.local.cachedNativeAudio(voice.ID, first, stage); found {
		t.Fatal("использован звук другой редакции")
	}
}

func TestNativeNarrationDrainsCachedClipBeforeReportingMissingAudio(t *testing.T) {
	l, err := openLocalLibrary(t.TempDir(), "drain", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.reader.Close)
	const id = "aabbccdd11223344556677889900dddd"
	if err := l.setLocked(id, localBook{Record: localRecord{ID: id, DeviceBook: true}}); err != nil {
		t.Fatal(err)
	}
	doc := &book.Document{ContentID: "drain-version", Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: "Первый фрагмент. Второй фрагмент."}}},
	}}
	first, _ := nextNativePhrase(doc, book.Position{})
	missing, _ := nextNativePhrase(doc, book.Position{Offset: first.end})
	voice := nativeNarrationVoice{ID: "test-drain", Label: "Голос"}
	audio := append(append([]byte("OggS"), make([]byte, 24)...), []byte("OpusHead")...)
	if err := l.saveNativeAudio(t.Context(), voice, first, audio); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &nativePlayback{s: &readerSession{local: l}, id: "speaker", doc: doc, dir: t.TempDir(),
		ctx: ctx, cancel: cancel, watch: func() {}, events: make(chan narrationandroid.State, 4),
		request: nativeNarrationRequest{BookID: id}, voice: voice, clips: map[int]nativeClip{},
		state: nativeNarrationState{Active: true, Wanted: true}}
	finishRequested, stopped, completed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(completed)
		p.run(book.Position{}, func(action string, _ map[string]any) error {
			switch action {
			case "append":
				p.events <- narrationandroid.State{ID: p.id, Seq: 1, Audible: 1, Wanted: true, Playing: true, Revision: 1}
			case "finish":
				close(finishRequested)
			case "stop":
				close(stopped)
			}
			return nil
		})
	}()
	select {
	case <-finishRequested:
	case <-stopped:
		t.Fatal("кешированный фрагмент остановлен до окончания")
	case <-time.After(2 * time.Second):
		t.Fatal("Media3 не получил сигнал завершения очереди")
	}
	select {
	case <-stopped:
		t.Fatal("плеер остановлен до подтверждения окончания Media3")
	default:
	}
	if state := p.snapshot(); !state.Active || state.Error != "" || state.Finished {
		t.Fatalf("незавершённая очередь преждевременно отмечена ошибкой: %+v", state)
	}
	p.events <- narrationandroid.State{ID: p.id, Seq: 1, Audible: 1, Finished: true, Revision: 2}
	select {
	case <-completed:
	case <-time.After(2 * time.Second):
		t.Fatal("подтверждение Media3 не завершило сеанс")
	}
	state := p.snapshot()
	if state.Active || state.Finished || state.Code != "narration_failed" || state.Error != errOfflineNarrationMissing.Error() ||
		state.Position == nil || *state.Position != first.position {
		t.Fatalf("конец кеша выдан за конец книги или потерян якорь: %+v", state)
	}
	if got := p.resumePosition(first.position); got != missing.position {
		t.Fatalf("повтор запускается не с первого отсутствующего фрагмента: %+v", got)
	}
}

func TestNativeShtormContextAcrossPhraseBoundaryAndCache(t *testing.T) {
	prefix := strings.Repeat("а ", 158)
	doc := &book.Document{ContentID: "yo-boundary", Chapters: []book.Chapter{
		{Blocks: []book.Block{{Text: prefix + "обо всем."}, {Text: prefix + "все готово."}, {Text: "Всем спасибо."}}},
	}}
	first, ok := nextNativePhrase(doc, book.Position{})
	if !ok || !strings.HasSuffix(first.text, "обо") {
		t.Fatalf("граница первой фразы: %+v", first)
	}
	second, ok := nextNativePhrase(doc, book.Position{Offset: first.end})
	if !ok || second.text != "всем." || second.position.Quote != second.text || second.position.Offset != 320 || second.end != 325 {
		t.Fatalf("изменён исходный диапазон: %+v", second)
	}
	if got := (&narration.ShtormWords{}).PassageFragments(second.passage()); len(got) != 1 || got[0] != "всём." {
		t.Fatalf("не учтён предыдущий фрагмент: %q", got)
	}
	third, ok := nextNativePhrase(doc, book.Position{Block: 1})
	if !ok || !strings.HasSuffix(third.text, "все") || !strings.HasSuffix(narration.ContextPronunciation(third.passage()), "всё") {
		t.Fatalf("не учтён следующий фрагмент: %+v", third)
	}
	plural, ok := nextNativePhrase(doc, book.Position{Block: 2})
	if !ok || narration.ContextPronunciation(plural.passage()) != plural.text {
		t.Fatalf("искажена форма множественного числа: %+v", plural)
	}
	library := &localLibrary{dir: t.TempDir()}
	voice := "shtorm-slow-q8:default"
	legacy := second
	legacy.before = ""
	if library.nativeAudioPath(voice, second) == library.nativeAudioPath(voice, legacy) {
		t.Fatal("исправленная фраза использует старый кеш")
	}
	custom := second
	custom.pronunciations = []book.Pronunciation{{Word: "всем", Spoken: "все́м"}}
	if library.nativeAudioPath(voice, second) == library.nativeAudioPath(voice, custom) {
		t.Fatal("поправка читателя использует звук с другим произношением")
	}
	uncorrected := plural
	uncorrected.before = ""
	if library.nativeAudioPath(voice, plural) != library.nativeAudioPath(voice, uncorrected) {
		t.Fatal("без необходимости изменён существующий ключ кеша")
	}
}

func TestNativeDecimalCacheUsesRussianVoiceAndPreservesLegacy(t *testing.T) {
	library := &localLibrary{dir: t.TempDir()}
	voice := nativeNarrationVoice{ID: "shtorm-slow-q8:default", Language: "ru"}
	english := nativeNarrationVoice{ID: "english", Language: "en"}
	phrase := nativePhrase{position: book.Position{ContentID: "decimal-proof"}, end: 12, text: "Число -12,5."}
	old := phrase.legacyCachePhrase()
	corrected := phrase.cachePhraseForVoice(voice)
	if library.nativeAudioPath(voice.ID, old) == library.nativeAudioPath(voice.ID, corrected) {
		t.Fatal("исправленная дробь использует старый кеш")
	}
	if library.nativeAudioPath(english.ID, old) != library.nativeAudioPath(english.ID, phrase.cachePhraseForVoice(english)) {
		t.Fatal("не изменившаяся нерусская озвучка потеряла кеш")
	}
	audio := append(append([]byte("OggS"), make([]byte, 24)...), []byte("OpusHead")...)
	for _, v := range []nativeNarrationVoice{voice, english} {
		if err := library.saveNativeAudio(t.Context(), v, old, audio); err != nil {
			t.Fatal(err)
		}
	}
	if _, found := library.cachedNativeAudio(voice.ID, corrected, ""); found {
		t.Fatal("новый ключ преждевременно вернул устаревший фрагмент")
	}
	if _, found := library.cachedNativeAudio(english.ID, phrase.cachePhraseForVoice(english), ""); !found {
		t.Fatal("старый нерусский фрагмент недоступен")
	}
	if err := library.saveNativeAudio(t.Context(), voice, corrected, audio); err != nil {
		t.Fatal(err)
	}
	for _, p := range []nativePhrase{old, corrected} {
		if _, found := library.cachedNativeAudio(voice.ID, p, ""); !found {
			t.Fatal("исправление не сохранило оба поколения русского фрагмента")
		}
	}
}
