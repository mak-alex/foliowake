package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"libreshelf/book"
)

const nativeChapterPhraseLimit = 2048

type nativePreparationState struct {
	Chapter   int    `json:"chapter"`
	Voice     string `json:"voice"`
	State     string `json:"state"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
	Error     string `json:"error,omitempty"`
	Code      string `json:"code,omitempty"`
}

type nativePreparation struct {
	session string
	cancel  context.CancelFunc
	mu      sync.Mutex
	state   nativePreparationState
}

func validNativeVoice(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 96
}

func (s *readerSession) canPrepareNative(stored localBook) bool {
	return s.online.Load() && s.pair.origin != nil && validBookID(stored.remoteID())
}

func (s *readerSession) nativeStatus(req nativeNarrationRequest, playback *nativePlayback) nativeNarrationState {
	status := playback.snapshot()
	status.Voices = []nativeNarrationVoice{}
	if req.Session == "" {
		return status
	}
	status.Available = status.Active
	opened, stored, ok := s.nativeReader(req.Session)
	if ok {
		status.CanPrepare = s.canPrepareNative(stored)
		chapter := req.Position.Chapter
		if chapter >= 0 && chapter < len(opened.Document.Chapters) {
			status.Voices = s.local.nativeCachedVoices(opened.Document.ContentID, chapter)
		}
		if shtormBookLanguage(stored) {
			for _, pack := range localShtormPacks {
				id := pack.voiceID()
				if _, _, ready := s.deviceShtormVoice(id, true); ready {
					index := slices.IndexFunc(status.Voices, func(voice nativeNarrationVoice) bool { return voice.ID == id })
					if index == -1 {
						status.Voices = append(status.Voices, nativeNarrationVoice{ID: id, Label: "Диктор", Model: pack.label, Language: "ru", OnDevice: true})
					} else {
						status.Voices[index].OnDevice = true
					}
				}
			}
		}
		status.Available = status.Available || status.CanPrepare || len(status.Voices) != 0
	}
	if s.preparation != nil && s.preparation.session == req.Session {
		prep := s.preparation.snapshot()
		status.Preparation = &prep
	}
	return status
}

func (s *readerSession) prepareNativeChapter(req nativeNarrationRequest) error {
	opened, stored, ok := s.nativeReader(req.Session)
	if !ok || req.BookID != stored.Record.ID || !s.canPrepareNative(stored) {
		return errors.New("подготовка озвучки требует сохранённой текстовой книги и подключения к домашнему серверу")
	}
	chapter, doc := req.Position.Chapter, opened.Document
	if chapter < 0 || chapter >= len(doc.Chapters) || !validNativeVoice(req.Voice) ||
		req.Position.ContentID != "" && req.Position.ContentID != doc.ContentID {
		return errors.New("недопустимые глава или голос озвучки")
	}
	if previous := s.preparation; previous != nil {
		state := previous.snapshot()
		if state.State == "running" {
			if previous.session == req.Session && state.Chapter == chapter && state.Voice == req.Voice {
				return nil
			}
			return errors.New("сначала завершите или отмените текущую подготовку озвучки")
		}
	}
	ctx, cancel := context.WithTimeout(s.ctx, 45*time.Minute)
	job := &nativePreparation{session: req.Session, cancel: cancel,
		state: nativePreparationState{Chapter: chapter, Voice: req.Voice, State: "running"}}
	s.preparation = job
	go job.run(ctx, s, doc, chapter, req.cacheVoice())
	return nil
}

func (p *nativePreparation) snapshot() nativePreparationState {
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.state
	if state.Error != "" {
		state.Code = "narration_failed"
	}
	return state
}

func (p *nativePreparation) run(ctx context.Context, s *readerSession, doc *book.Document, chapter int, voice nativeNarrationVoice) {
	defer p.cancel()
	err := p.renderChapter(ctx, s, doc, chapter, voice)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		p.state.State = "cancelled"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		p.state.State, p.state.Error = "error", "время подготовки главы истекло"
	case err != nil:
		p.state.State, p.state.Error = "error", err.Error()
	default:
		p.state.State = "done"
	}
}

func (p *nativePreparation) renderChapter(ctx context.Context, s *readerSession, doc *book.Document, chapter int, voice nativeNarrationVoice) error {
	var phrases []nativePhrase
	rules := s.local.preferences.Snapshot().Reader.Pronunciations
	pos := book.Position{Chapter: chapter}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		phrase, ok := nextNativePhraseBefore(doc, pos, chapter+1)
		if !ok {
			break
		}
		if len(phrases) == nativeChapterPhraseLimit {
			return errors.New("глава слишком длинная для подготовки целиком")
		}
		phrase.pronunciations = rules
		phrases = append(phrases, phrase.cachePhraseForVoice(voice))
		pos = phrase.position
		pos.Offset = phrase.end
	}
	if len(phrases) == 0 {
		return errors.New("в этой главе нет текста для озвучки")
	}
	p.mu.Lock()
	p.state.Total = len(phrases)
	p.mu.Unlock()
	for _, phrase := range phrases {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := s.nativeAudio(ctx, p.session, voice, phrase, ""); err != nil {
			return err
		}
		p.mu.Lock()
		p.state.Completed++
		p.mu.Unlock()
	}
	for _, phrase := range phrases {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := s.local.cachedNativeAudio(voice.ID, phrase, ""); !ok {
			if _, legacy := s.local.cachedNativeAudio(voice.ID, phrase.legacyCachePhrase(), ""); !legacy {
				return errors.New("в кеше недостаточно места для всей главы")
			}
		}
	}
	return nil
}
