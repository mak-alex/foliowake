package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"libreshelf-android/internal/narrationandroid"
	"libreshelf/book"
	"libreshelf/narration"
	"libreshelf/reader"
)

type nativeNarrationRequest struct {
	Action    string               `json:"action"`
	Session   string               `json:"session"`
	BookID    string               `json:"book_id"`
	Position  book.Position        `json:"position"`
	Voice     string               `json:"voice"`
	VoiceInfo nativeNarrationVoice `json:"voice_info"`
	Speed     float32              `json:"speed"`
	Title     string               `json:"title"`
	Author    string               `json:"author"`
}

type nativeNarrationState struct {
	Available    bool                    `json:"available"`
	Active       bool                    `json:"active"`
	Wanted       bool                    `json:"wanted"`
	Playing      bool                    `json:"playing"`
	Loading      bool                    `json:"loading"`
	OnDevice     bool                    `json:"on_device,omitempty"`
	Finished     bool                    `json:"finished"`
	Error        string                  `json:"error,omitempty"`
	Code         string                  `json:"code,omitempty"`
	Position     *book.Position          `json:"position,omitempty"`
	Phrase       string                  `json:"phrase,omitempty"`
	ChapterTitle string                  `json:"chapter_title,omitempty"`
	CanPrepare   bool                    `json:"can_prepare"`
	Voices       []nativeNarrationVoice  `json:"voices"`
	Preparation  *nativePreparationState `json:"preparation,omitempty"`
}

type nativePlayback struct {
	s            *readerSession
	id           string
	request      nativeNarrationRequest
	language     androidLanguage
	voice        nativeNarrationVoice
	doc          *book.Document
	dir          string
	ctx          context.Context
	cancel       context.CancelFunc
	base         book.Position
	watch        func()
	events       chan narrationandroid.State
	mu           sync.Mutex
	state        nativeNarrationState
	clips        map[int]nativeClip
	played       int
	rev          int
	drainError   error
	drained      bool
	retry        book.Position
	serverBook   bool
	russian      bool
	words        *narration.ShtormWords
	wordsChapter int

	pronunciations []book.Pronunciation
}

type nativeClip struct {
	phrase   nativePhrase
	path     string
	err      error
	onDevice bool
}

func (s *readerSession) nativeNarration(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req nativeNarrationRequest
	if r.Method == http.MethodGet {
		req.Session = r.URL.Query().Get("session")
		req.Position.Chapter, _ = strconv.Atoi(r.URL.Query().Get("chapter"))
	} else {
		client := r.Header.Get("X-LibreShelf-Client")
		if client != "web" && client != "android" {
			offlineError(w, 403, "invalid_client", "Действие доступно только в LibreShelf")
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF || !readerID(req.Session) {
			offlineError(w, 400, "invalid_request", "Некорректные параметры плеера")
			return
		}
	}
	s.narrationMu.Lock()
	defer s.narrationMu.Unlock()
	p := s.playback
	if p != nil && req.Session != p.request.Session {
		p = nil
	}
	var err error
	switch {
	case r.Method == http.MethodGet:
		offlineJSON(w, 200, s.nativeStatus(req, p))
		return
	case req.Action == "prepare":
		err = s.prepareNativeChapter(req)
	case req.Action == "cancel_prepare":
		if s.preparation != nil && s.preparation.session == req.Session {
			s.preparation.cancel()
		}
	case req.Action == "start":
		p, err = s.startNativeNarration(req)
	case req.Action == "stop" && p != nil:
		p.stop()
	case req.Action == "voice" && p != nil:
		previous := p.snapshot()
		next := p.request
		next.Voice = req.Voice
		next.VoiceInfo = req.VoiceInfo
		if previous.Position != nil {
			next.Position = *previous.Position
		}
		if previous.Wanted {
			p, err = s.startNativeNarration(next)
		} else {
			p.stop()
		}
	case req.Action == "speed" && p != nil:
		if req.Speed < .5 || req.Speed > 3 {
			err = errors.New("недопустимая скорость воспроизведения")
		} else if p.snapshot().Active {
			err = p.call("speed", map[string]any{"id": p.id, "speed": req.Speed})
			if err == nil {
				p.request.Speed = req.Speed
			}
		}
	case (req.Action == "play" || req.Action == "pause") && p != nil && p.snapshot().Active:
		err = p.call(req.Action, map[string]any{"id": p.id})
	case req.Action != "play" && req.Action != "pause" && req.Action != "stop" && req.Action != "voice" && req.Action != "speed":
		err = errors.New("неизвестная команда плеера")
	}
	if err != nil {
		offlineError(w, 409, "narration_unavailable", err.Error())
		return
	}
	offlineJSON(w, 200, s.nativeStatus(req, p))
}

func (s *readerSession) nativeReader(session string) (*reader.Session, localBook, bool) {
	if !readerID(session) || s.local == nil {
		return nil, localBook{}, false
	}
	l := s.local
	opened, err := l.reader.Get(session)
	if err != nil || opened.Document.Capabilities.FixedLayout || !opened.Document.Capabilities.Text {
		return nil, localBook{}, false
	}
	l.remoteMu.Lock()
	bound := l.readers[session]
	l.remoteMu.Unlock()
	stored, ok := l.get(bound.localBookID)
	return opened, stored, ok && bound.localContentID == opened.Document.ContentID && l.localPath(stored) != ""
}

func (s *readerSession) startNativeNarration(req nativeNarrationRequest) (*nativePlayback, error) {
	l := s.local
	opened, stored, ok := s.nativeReader(req.Session)
	if !ok || req.BookID != stored.Record.ID {
		return nil, errors.New("для фоновой озвучки нужна текстовая книга, сохранённая на устройстве")
	}
	doc := opened.Document
	pos := req.Position
	if pos.ContentID != "" && pos.ContentID != doc.ContentID || pos.Chapter < 0 || pos.Chapter >= len(doc.Chapters) || pos.Block < 0 || pos.Offset < 0 || !validNativeVoice(req.Voice) {
		return nil, errors.New("позиция озвучки недоступна в этой редакции книги")
	}
	if previous := s.playback; previous != nil && previous.request.Session == req.Session &&
		previous.request.BookID == req.BookID && previous.voice.ID == req.Voice {
		pos = previous.resumePosition(pos)
	}
	russian := shtormBookLanguage(stored)
	pronunciations := l.preferences.Snapshot().Reader.Pronunciations
	if !s.canPrepareNative(stored) {
		first, ok := nextNativePhrase(doc, pos)
		if !ok {
			return nil, errors.New("после этой позиции нет текста для озвучки")
		}
		first.pronunciations = pronunciations
		first = first.cachePhraseForVoice(req.cacheVoice())
		_, _, installed := s.deviceShtormVoice(req.Voice, russian)
		if _, cached := l.cachedNativeAudio(req.Voice, first, ""); !cached && !installed {
			if _, legacy := l.cachedNativeAudio(req.Voice, first.legacyCachePhrase(), ""); !legacy {
				return nil, errOfflineNarrationMissing
			}
		}
	}
	if req.Speed == 0 {
		req.Speed = 1
	}
	if req.Speed < .5 || req.Speed > 3 {
		return nil, errors.New("недопустимая скорость воспроизведения")
	}
	if s.playback != nil {
		s.playback.stop()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	dir, err := os.MkdirTemp(l.dir, "narration-")
	if err != nil {
		cancel()
		return nil, errors.New("не удалось выделить место для плеера")
	}
	if item, ok := l.get(req.BookID); ok {
		stored = item
	}
	p := &nativePlayback{s: s, id: rand.Text(), request: req, language: s.nativeAndroidLanguage(), voice: req.cacheVoice(), doc: doc, dir: dir, ctx: ctx, cancel: cancel, base: stored.Record.State.Position,
		serverBook: validBookID(stored.remoteID()), russian: russian, pronunciations: pronunciations,
		state: nativeNarrationState{Available: true, Active: true, Wanted: true, Loading: true}, events: make(chan narrationandroid.State, 16), clips: map[int]nativeClip{}}
	p.watch = narrationandroid.OnState(func(event narrationandroid.State) {
		if event.ID != p.id || p.ctx.Err() != nil {
			return
		}
		select {
		case p.events <- event:
		default:
			select {
			case <-p.events:
			default:
			}
			select {
			case p.events <- event:
			default:
			}
		}
	})
	if err := p.call("start", map[string]any{"id": p.id, "title": stored.Record.Metadata.Title, "author": strings.Join(stored.Record.Metadata.Authors, ", "), "speed": req.Speed}); err != nil {
		p.watch()
		p.cancel()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	s.playback = p
	go p.run(pos, p.call)
	return p, nil
}

func (p *nativePlayback) snapshot() nativeNarrationState {
	if p == nil {
		return nativeNarrationState{Available: true}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.state
	if state.Error != "" {
		state.Code = "narration_failed"
	}
	return state
}

func (p *nativePlayback) call(action string, args map[string]any) error {
	args["ui_language"] = p.language
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var event narrationandroid.State
	if err := narrationandroid.Call(ctx, action, args, &event); err != nil {
		return err
	}
	if action != "start" && action != "append" {
		p.update(event)
	}
	return nil
}

func (p *nativePlayback) stop() {
	if p.snapshot().Active {
		_ = p.call("stop", map[string]any{"id": p.id})
	}
	p.cancel()
	p.mu.Lock()
	p.state.Active, p.state.Wanted, p.state.Playing, p.state.Loading = false, false, false, false
	p.drained = false
	p.mu.Unlock()
}

func (p *nativePlayback) resumePosition(position book.Position) book.Position {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.drained && p.state.Position != nil && position == *p.state.Position {
		return p.retry
	}
	return position
}

func (s *readerSession) stopNativeReader(id string) {
	s.narrationMu.Lock()
	defer s.narrationMu.Unlock()
	if s.playback != nil && s.playback.request.Session == id {
		s.playback.stop()
	}
	if s.preparation != nil && s.preparation.session == id {
		s.preparation.cancel()
	}
}

func (p *nativePlayback) update(event narrationandroid.State) {
	if event.ID != p.id {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || !p.state.Active || event.Revision < p.rev {
		return
	}
	p.rev = event.Revision
	p.state.Wanted, p.state.Playing, p.state.Loading = event.Wanted, event.Playing, event.Loading
	p.state.Finished = event.Finished && p.drainError == nil
	if event.Error != "" {
		p.state.Error = event.Error
	}
	audible := event.Audible
	if event.Playing {
		audible = max(audible, event.Seq)
	}
	if audible > p.played {
		clip, ok := p.clips[audible]
		if !ok {
			return
		}
		p.played = audible
		position := clip.phrase.position
		p.state.Position, p.state.Phrase = &position, clip.phrase.text
		p.state.OnDevice = clip.onDevice
		p.state.ChapterTitle = p.doc.Chapters[position.Chapter].Title
		if err := p.save(position); err != nil {
			p.state.Error = err.Error()
		}
		for sequence, item := range p.clips {
			if sequence < audible {
				_ = os.Remove(item.path)
				delete(p.clips, sequence)
			}
		}
	}
	if event.Finished && p.drainError != nil && p.state.Error == "" {
		p.state.Error = p.drainError.Error()
		p.state.Active, p.state.Wanted, p.state.Playing, p.state.Loading = false, false, false, false
		p.drained = true
	}
}

func (p *nativePlayback) save(position book.Position) error {
	l := p.s.local
	if !l.preferences.Snapshot().Reader.RememberPosition {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	id := p.request.BookID
	item, ok := l.books[id]
	if !ok || item.Record.State.Position != p.base {
		return errors.New("место чтения изменилось; откройте книгу повторно")
	}
	if item.Record.State.Position == position {
		return nil
	}
	item.Record.State.Position, item.Record.State.UpdatedAt = position, time.Now().UnixMilli()
	item.Pending = !item.Record.DeviceBook || item.ImportName != ""
	if err := l.setLocked(id, item); err != nil {
		return errors.New("не удалось сохранить позицию озвучивания")
	}
	p.base = position
	if item.Pending && !item.Conflict {
		p.s.wakeOffline()
	}
	return nil
}

func (p *nativePlayback) run(position book.Position, call func(string, map[string]any) error) {
	defer func() {
		p.cancel()
		p.watch()
		_ = call("stop", map[string]any{"id": p.id})
		p.releaseShtorm()
		_ = os.RemoveAll(p.dir)
		p.mu.Lock()
		p.state.Active, p.state.Playing, p.state.Wanted, p.state.Loading = false, false, false, false
		p.doc, p.clips = nil, nil
		p.mu.Unlock()
	}()
	var pending <-chan nativeClip
	var rendering sync.WaitGroup
	defer func() { p.cancel(); rendering.Wait() }()
	sequence, allPrepared := 1, false
	for {
		p.mu.Lock()
		state, played := p.state, p.played
		p.mu.Unlock()
		if state.Finished || state.Error != "" {
			return
		}
		if state.Wanted && pending == nil && !allPrepared && sequence <= played+2 {
			if phrase, ok := nextNativePhrase(p.doc, position); ok {
				result := make(chan nativeClip, 1)
				pending = result
				rendering.Go(func() { result <- p.synthesize(phrase) })
			} else {
				allPrepared = true
				if err := call("finish", map[string]any{"id": p.id}); err != nil {
					p.fail(err)
					return
				}
				continue
			}
		}
		select {
		case <-p.ctx.Done():
			return
		case event := <-p.events:
			p.update(event)
		case clip := <-pending:
			pending = nil
			if clip.err != nil {
				if p.ctx.Err() != nil {
					return
				}
				if sequence == 1 {
					p.fail(clip.err)
					return
				}
				// Ошибка загрузки следующей фразы не должна прерывать уже принятую очередь.
				p.mu.Lock()
				p.drainError, p.retry = clip.err, clip.phrase.position
				p.mu.Unlock()
				allPrepared = true
				if err := call("finish", map[string]any{"id": p.id}); err != nil {
					p.fail(clip.err)
					return
				}
				continue
			}
			p.mu.Lock()
			p.clips[sequence] = clip
			p.mu.Unlock()
			if err := call("append", map[string]any{"id": p.id, "seq": sequence, "path": clip.path}); err != nil {
				p.fail(err)
				return
			}
			sequence++
			position = clip.phrase.position
			position.Offset = clip.phrase.end
		}
	}
}

func (p *nativePlayback) fail(err error) {
	p.mu.Lock()
	p.state.Error = err.Error()
	p.mu.Unlock()
}

func (p *nativePlayback) synthesize(phrase nativePhrase) nativeClip {
	phrase.pronunciations = p.pronunciations
	phrase = phrase.cachePhraseForVoice(p.voice)
	if corrected := narration.WithPronunciation(phrase.text, p.doc.ContentID, p.pronunciations); corrected != phrase.text {
		if model, dictionary, available := p.s.deviceShtormVoice(p.voice.ID, p.russian); available {
			return p.synthesizeOnDevice(phrase, model, dictionary)
		}
	}
	if path, ok, err := p.s.cachedNarrationAudio(p.ctx, p.voice.ID, phrase, p.dir); err != nil {
		return nativeClip{phrase: phrase, err: err}
	} else if ok {
		if p.serverBook && p.s.online.Load() {
			p.releaseShtorm()
		}
		return nativeClip{path: path, phrase: phrase}
	}
	err := errOfflineNarrationMissing
	if p.serverBook && p.s.online.Load() {
		if p.request.VoiceInfo.ID == p.voice.ID && p.request.VoiceInfo.OnDevice {
			if model, dictionary, available := p.s.deviceShtormVoice(p.voice.ID, p.russian); available {
				return p.synthesizeOnDevice(phrase, model, dictionary)
			}
		}
		var path string
		path, err = p.s.nativeAudio(p.ctx, p.request.Session, p.voice, phrase, p.dir)
		if err == nil {
			p.releaseShtorm()
		}
		serverUnavailable := errors.Is(err, errNarrationServerUnreachable) || errors.Is(err, narration.ErrUnavailable)
		if err == nil || p.ctx.Err() != nil || p.s.online.Load() && !serverUnavailable {
			return nativeClip{path: path, phrase: phrase, err: err}
		}
	}
	if model, dictionary, available := p.s.deviceShtormVoice(p.voice.ID, p.russian); available {
		return p.synthesizeOnDevice(phrase, model, dictionary)
	}
	if narration.ContextPronunciationKey(phrase.passage()) != "" {
		if path, ok, cacheErr := p.s.cachedNarrationAudio(p.ctx, p.voice.ID, phrase.legacyCachePhrase(), p.dir); ok || cacheErr != nil {
			return nativeClip{path: path, phrase: phrase, err: cacheErr}
		}
	}
	return nativeClip{phrase: phrase, err: err}
}
