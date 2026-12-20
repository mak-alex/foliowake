package book

import (
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

// Pronunciation меняет только ударение или ё. Пустой ContentID означает общий словарь профиля.
type Pronunciation struct {
	ContentID string `json:"content_id,omitempty"`
	Word      string `json:"word"`
	Spoken    string `json:"spoken"`
}

// Pronunciation validation errors retain the existing diagnostic text.
var (
	ErrPronunciationLimit = errors.New("в словаре ударений допускается до 256 записей")
	ErrPronunciationRule  = errors.New("укажите одно русское слово и тот же вариант с ударением или буквой ё")
)

func ValidatePronunciations(rules []Pronunciation) error {
	if len(rules) > 256 {
		return ErrPronunciationLimit
	}
	seen := make(map[[2]string]bool, len(rules))
	for _, rule := range rules {
		key := [2]string{rule.ContentID, rule.Word}
		if seen[key] || !rule.valid() {
			return ErrPronunciationRule
		}
		seen[key] = true
	}
	return nil
}

func (p Pronunciation) valid() bool {
	if p.ContentID != "" {
		id, ok := strings.CutPrefix(p.ContentID, "sha256:")
		if !ok || len(id) != 64 || id != strings.ToLower(id) {
			return false
		}
		if _, err := hex.DecodeString(id); err != nil {
			return false
		}
	}
	if p.Word == "" || utf8.RuneCountInString(p.Word) > 64 || len(p.Spoken) > 130 {
		return false
	}
	for _, letter := range p.Word {
		if (letter < 'а' || letter > 'я') && letter != 'ё' {
			return false
		}
	}
	var previous rune
	marks := 0
	for _, letter := range p.Spoken {
		if letter == '\u0301' {
			marks++
			if marks > 1 || !strings.ContainsRune("аеёиоуыэюя", previous) {
				return false
			}
		}
		previous = letter
	}
	base := strings.ReplaceAll(p.Spoken, "\u0301", "")
	return p.Word != p.Spoken && strings.ReplaceAll(base, "ё", "е") == strings.ReplaceAll(p.Word, "ё", "е")
}
