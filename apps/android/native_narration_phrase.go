package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"libreshelf/book"
	"libreshelf/narration"
)

type nativePhrase struct {
	position       book.Position
	end            int
	text           string
	before, after  string
	pronunciations []book.Pronunciation
	legacyAudio    bool
}

func (p nativePhrase) passage() narration.Passage {
	return narration.Passage{Text: p.text, Before: p.before, After: p.after, ContentID: p.position.ContentID, Pronunciations: p.pronunciations}
}

func (p nativePhrase) legacyCachePhrase() nativePhrase {
	p.legacyAudio = true
	return p
}

func (p nativePhrase) cachePhraseForVoice(voice nativeNarrationVoice) nativePhrase {
	if voice.Language != "" && voice.Language != "ru" {
		return p.legacyCachePhrase()
	}
	return p
}

func nextNativePhrase(doc *book.Document, pos book.Position) (nativePhrase, bool) {
	return nextNativePhraseBefore(doc, pos, len(doc.Chapters))
}

func nextNativePhraseBefore(doc *book.Document, pos book.Position, endChapter int) (nativePhrase, bool) {
	for chapterIndex := pos.Chapter; chapterIndex < endChapter; chapterIndex++ {
		chapter := doc.Chapters[chapterIndex]
		first := 0
		if chapterIndex == pos.Chapter {
			first = pos.Block
		}
		for blockIndex := first; blockIndex < len(chapter.Blocks); blockIndex++ {
			block := chapter.Blocks[blockIndex]
			offset := 0
			if chapterIndex == pos.Chapter && blockIndex == pos.Block {
				offset = pos.Offset
			}
			if phrase, start, end := nativeSentence(block.Text, offset); phrase != "" {
				blockFraction := float64(start) / float64(max(1, utf8.RuneCountInString(block.Text)))
				chapterFraction := (float64(blockIndex) + blockFraction) / float64(max(1, len(chapter.Blocks)))
				runes := []rune(phrase)
				position := book.Position{ContentID: doc.ContentID, Chapter: chapterIndex, Block: blockIndex, Offset: start,
					Fraction: (float64(chapterIndex) + chapterFraction) / float64(len(doc.Chapters)), Quote: string(runes[:min(80, len(runes))])}
				all := []rune(block.Text)
				return nativePhrase{position: position, end: end, text: phrase,
					before: string(all[max(0, start-120):start]), after: string(all[end:min(len(all), end+120)])}, true
			}
		}
	}
	return nativePhrase{}, false
}

func nativeSentence(text string, offset int) (phrase string, start, end int) {
	const maxPhrase = 320
	state, base := -1, 0
	for text != "" {
		sentence, remaining, nextState := uniseg.FirstSentenceInString(text, state)
		text, state = remaining, nextState
		runes := []rune(sentence)
		for left := 0; left < len(runes); {
			right := min(left+maxPhrase, len(runes))
			if right < len(runes) {
				for index := right - 1; index >= left+maxPhrase/2; index-- {
					if unicode.IsSpace(runes[index]) {
						right = index + 1
						break
					}
				}
			}
			start, end = left, right
			for start < end && unicode.IsSpace(runes[start]) {
				start++
			}
			for end > start && unicode.IsSpace(runes[end-1]) {
				end--
			}
			if base+end > offset {
				candidate := string(runes[start:end])
				if strings.ContainsFunc(candidate, func(ch rune) bool { return unicode.IsLetter(ch) || unicode.IsNumber(ch) }) {
					return candidate, base + start, base + end
				}
			}
			left = right
		}
		base += len(runes)
	}
	return "", 0, 0
}
