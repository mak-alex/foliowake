package main

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"libreshelf-android/internal/phononandroid"
	"libreshelf/narration"
)

func shtormBookLanguage(book localBook) bool {
	lang := strings.ToLower(strings.TrimSpace(book.Record.Metadata.Language))
	if index := strings.IndexAny(lang, "-_"); index >= 0 {
		lang = lang[:index]
	}
	return lang == "" || lang == "und" || lang == "ru" || lang == "rus"
}

func (s *readerSession) deviceShtormVoice(id string, russian bool) (string, string, bool) {
	if !russian || !phononandroid.Supported() {
		return "", "", false
	}
	return s.localShtormModel(id)
}

func (p *nativePlayback) synthesizeOnDevice(phrase nativePhrase, model, dictionary string) nativeClip {
	ctx, cancel := context.WithTimeout(p.ctx, 90*time.Second)
	defer cancel()
	chapter := phrase.position.Chapter
	if p.words == nil || p.wordsChapter != chapter {
		var texts []string
		for _, block := range p.doc.Chapters[chapter].Blocks {
			if err := ctx.Err(); err != nil {
				return nativeClip{phrase: phrase, err: err}
			}
			texts = append(texts, block.Text)
		}
		words, err := narration.LoadShtormWords(ctx, dictionary, texts)
		if err != nil {
			return nativeClip{phrase: phrase, err: errors.New("не удалось загрузить словарь ударений офлайн-голоса")}
		}
		p.words, p.wordsChapter = words, chapter
	}
	path := filepath.Join(p.dir, rand.Text()+".wav")
	if err := phononandroid.Synthesize(ctx, model, p.words.PassageFragments(phrase.passage()), path); err != nil {
		return nativeClip{phrase: phrase, err: err}
	}
	return nativeClip{path: path, phrase: phrase, onDevice: true}
}

func (p *nativePlayback) releaseShtorm() {
	if p.words != nil {
		p.words = nil
		phononandroid.Release()
	}
}
