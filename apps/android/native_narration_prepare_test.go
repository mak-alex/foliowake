package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/narration"
)

func TestAndroidPreparesWholeChapterAndReusesItWithoutServer(t *testing.T) {
	const id = "aabbccdd11223344556677889900cccc"
	content := []byte("Все готово. Вторая фраза.")
	audio := append(append([]byte("OggS"), make([]byte, 24)...), []byte("OpusHead")...)
	var fingerprint atomic.Pointer[string]
	var requests atomic.Int32
	var voiceUnavailable atomic.Bool
	var upgraded atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			offlineJSON(w, 200, map[string]any{"version": "test", "ready": true})
		case "/api/v1/reading/continue":
			offlineJSON(w, 200, emptyOfflinePage())
		case "/api/v1/books/" + id + "/open":
			if version := fingerprint.Load(); version != nil {
				offlineJSON(w, 200, onlineReader{ID: "paired-reflow-reader", BookID: id, ContentID: *version, Capabilities: book.Capabilities{Text: true}})
			} else {
				http.NotFound(w, r)
			}
		case "/api/v1/reader/paired-reflow-reader/narration":
			if voiceUnavailable.Load() {
				offlineError(w, http.StatusServiceUnavailable, "narration_unavailable", narration.ErrUnavailable.Error())
				return
			}
			var fragment struct {
				Chapter int
				Block   int
				Start   int
				End     int
				Voice   string
			}
			number := requests.Add(1)
			if err := json.NewDecoder(r.Body).Decode(&fragment); err != nil || fragment.Chapter != 0 || fragment.Block != 0 ||
				fragment.Voice != "test-neural" || fragment.End <= fragment.Start || (number == 1 && fragment.Start != 0) ||
				(number == 2 && fragment.Start <= 0) || !strings.Contains(r.Header.Get("Accept"), "audio/ogg") {
				t.Errorf("неверный запрос подготовки: %+v, %v", fragment, err)
			}
			w.Header().Set("Content-Type", "audio/ogg")
			if upgraded.Load() && fragment.Start == 0 {
				w.Header().Set(narration.ContextPronunciationHeader, narration.ContextPronunciationKey(narration.Passage{Text: "Все готово."}))
				_, _ = w.Write(append(bytes.Clone(audio), []byte("corrected")...))
				return
			}
			_, _ = w.Write(audio)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	origin, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newOfflineSession(t.Context(), pairing{origin: origin}, server.Client(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	record := localRecord{ID: id, Format: "txt", Metadata: book.Metadata{Title: "Озвучиваемая книга"}}
	if _, err := atomicOfflineFile(s.local.bookDir(record), localBookName(id, record.Format), bytes.NewReader(content), 4096); err != nil {
		t.Fatal(err)
	}
	s.local.mu.Lock()
	err = s.local.setLocked(id, localBook{Record: record, Bytes: int64(len(content))})
	s.local.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any, out any) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, s.androidOrigin()+path, bytes.NewReader(data))
		r.Header.Set("X-LibreShelf-Client", "android")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s: HTTP %d %s", path, w.Code, w.Body)
		}
	}
	var opened onlineReader
	call(http.MethodPost, "/api/v1/books/"+id+"/open", map[string]any{}, &opened)
	fingerprint.Store(&opened.ContentID)
	s.online.Store(true)
	voice := nativeNarrationVoice{ID: "test-neural", Label: "Диктор", Model: "Тест", Language: "ru"}
	var state nativeNarrationState
	call(http.MethodPost, "/android/narration", nativeNarrationRequest{
		Action: "prepare", Session: opened.ID, BookID: id, Voice: voice.ID, VoiceInfo: voice,
		Position: book.Position{ContentID: opened.ContentID, Offset: 20},
	}, &state)
	for until := time.Now().Add(4 * time.Second); state.Preparation != nil && state.Preparation.State == "running" && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
		call(http.MethodGet, "/android/narration?session="+opened.ID+"&chapter=0", nil, &state)
	}
	if state.Preparation == nil || state.Preparation.State != "done" || state.Preparation.Completed != 2 || state.Preparation.Total != 2 || requests.Load() != 2 {
		t.Fatalf("подготовка целой главы не завершилась: %+v, запросов %d", state.Preparation, requests.Load())
	}

	s.online.Store(false)
	session, err := s.local.reader.Get(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	phrase, ok := nextNativePhrase(session.Document, book.Position{Offset: 20})
	if !ok || phrase.text != "Вторая фраза." {
		t.Fatalf("неверная фраза: %+v", phrase)
	}
	if _, err := s.nativeAudio(t.Context(), opened.ID, voice, phrase, t.TempDir()); err != nil || requests.Load() != 2 {
		t.Fatalf("после отключения фрагмент запрошен у сервера: %v", err)
	}

	first, ok := nextNativePhrase(session.Document, book.Position{})
	if !ok || first.text != "Все готово." || narration.ContextPronunciationKey(first.passage()) == "" {
		t.Fatalf("не найден контекстный фрагмент: %+v", first)
	}
	if _, cached := s.local.cachedNativeAudio(voice.ID, first, ""); cached {
		t.Fatal("старый сервер отравил новый кеш произношения")
	}
	playback := &nativePlayback{s: s, ctx: t.Context(), doc: session.Document, voice: voice, dir: t.TempDir()}
	clip := playback.synthesize(first)
	if clip.err != nil || clip.phrase.position != first.position || !strings.HasSuffix(clip.path, ".ogg") {
		t.Fatalf("старый кеш недоступен офлайн: %+v", clip)
	}
	s.online.Store(true)
	upgraded.Store(true)
	if _, err := s.nativeAudio(t.Context(), opened.ID, voice, first, ""); err != nil || requests.Load() != 3 {
		t.Fatalf("не обновлён фрагмент при обновлении сервера: %v", err)
	}
	if _, cached := s.local.cachedNativeAudio(voice.ID, first, ""); !cached {
		t.Fatal("подтверждённый сервером фрагмент не сохранился")
	}

	s.online.Store(true)
	voiceUnavailable.Store(true)
	voice.ID = "missing-device-voice"
	if _, err := s.nativeAudio(t.Context(), opened.ID, voice, phrase, t.TempDir()); !errors.Is(err, narration.ErrUnavailable) {
		t.Fatalf("нельзя распознать отсутствие голоса сервера: %v", err)
	}
}

func TestNativePreparationRecoveryPreservesRawError(t *testing.T) {
	const raw = "время подготовки главы истекло"
	job := &nativePreparation{state: nativePreparationState{State: "error", Error: raw}}
	if got := job.snapshot(); got.Code != "narration_failed" || got.Error != raw || got.State != "error" {
		t.Fatalf("подготовка: %+v", got)
	}
}
