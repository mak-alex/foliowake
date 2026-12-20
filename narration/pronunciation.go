package narration

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"libreshelf/book"
)

var pronunciationWord = regexp.MustCompile(`[\pL\pM\pN]+`)

// WithPronunciation меняет только отправляемый синтезатору текст. Якорь остаётся в исходном тексте.
func WithPronunciation(text, contentID string, rules []book.Pronunciation) string {
	words := pronunciationRules(contentID, rules)
	if len(words) == 0 {
		return text
	}
	return pronunciationWord.ReplaceAllStringFunc(text, func(original string) string {
		if pronounced := pronunciationFor(original, words); pronounced != "" {
			return pronounced
		}
		return original
	})
}

func pronunciationRules(contentID string, rules []book.Pronunciation) map[string]string {
	var words map[string]string
	for _, rule := range rules {
		if rule.ContentID != "" && rule.ContentID != contentID {
			continue
		}
		if words == nil {
			words = map[string]string{}
		}
		if words[rule.Word] == "" || rule.ContentID != "" {
			words[rule.Word] = rule.Spoken
		}
	}
	return words
}

func pronunciationFor(original string, words map[string]string) string {
	if len(words) == 0 {
		return ""
	}
	word := strings.ReplaceAll(strings.ToLower(norm.NFC.String(original)), "\u0301", "")
	if pronounced := words[word]; pronounced != "" {
		return matchWordCase(original, pronounced)
	}
	return ""
}

func matchWordCase(original, word string) string {
	if original == strings.ToUpper(original) {
		return strings.ToUpper(word)
	}
	if first, _ := utf8.DecodeRuneInString(original); unicode.IsUpper(first) {
		letter, size := utf8.DecodeRuneInString(word)
		return string(unicode.ToUpper(letter)) + word[size:]
	}
	return word
}
