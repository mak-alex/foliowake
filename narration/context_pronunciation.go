package narration

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const ContextPronunciationHeader = "X-Foliowake-Narration-Context"

// ContextPronunciationKey identifies changes to spoken text, leaving unchanged legacy clips usable.
func ContextPronunciationKey(passage Passage) string {
	spoken := ContextPronunciation(passage)
	if spoken == norm.NFC.String(passage.Text) {
		return ""
	}
	digest := sha256.Sum256([]byte("context-v1\n" + spoken))
	return hex.EncodeToString(digest[:])
}

// ContextPronunciation chooses a spoken variant without modifying the passage or its anchors.
func ContextPronunciation(passage Passage) string {
	before, original, after := norm.NFC.String(passage.Before), norm.NFC.String(passage.Text), norm.NFC.String(passage.After)
	text := before + original + after
	start, end := len(before), len(before)+len(original)
	words := pronunciationWord.FindAllStringIndex(text, -1)
	rules := pronunciationRules(passage.ContentID, passage.Pronunciations)
	var result strings.Builder
	cursor := start
	for i, word := range words {
		if word[0] < start || word[1] > end {
			continue
		}
		visible := text[word[0]:word[1]]
		variant := pronunciationFor(visible, rules)
		if variant == "" {
			variant = contextualVariant(text, words, i)
			if variant != "" {
				variant = matchWordCase(visible, variant)
			}
		}
		if variant == "" {
			continue
		}
		result.WriteString(text[cursor:word[0]])
		result.WriteString(variant)
		cursor = word[1]
	}
	result.WriteString(text[cursor:end])
	return russianCommaDecimals(result.String(), before, after)
}

func contextualVariant(text string, words [][]int, index int) string {
	word := strings.ToLower(text[words[index][0]:words[index][1]])
	// Только соседние слова одной фразы, без пунктуации или границы абзаца.
	neighbor := func(distance int) string {
		other := index + distance
		if other < 0 || other >= len(words) {
			return ""
		}
		for i := min(index, other); i < max(index, other); i++ {
			gap := text[words[i][1]:words[i+1][0]]
			if gap == "" || strings.ContainsAny(gap, "\r\n") || strings.TrimSpace(gap) != "" {
				return ""
			}
		}
		return strings.ToLower(text[words[other][0]:words[other][1]])
	}
	terminal := func(distance int) bool {
		if index+distance >= len(words) {
			return false
		}
		tail := strings.TrimLeftFunc(text[words[index+distance][1]:], func(r rune) bool { return unicode.IsSpace(r) && r != '\n' && r != '\r' })
		first, _ := utf8.DecodeRuneInString(tail)
		return tail == "" || strings.ContainsRune(".!?…;»”\"\r\n", first)
	}
	switch word {
	case "всем":
		switch neighbor(-1) {
		case "во", "обо", "на", "при":
			return "всём"
		}
	case "все":
		switch neighbor(1) {
		case "готово", "сделано", "решено", "кончено", "пропало":
			return "всё"
		case "хорошо", "плохо", "понятно", "ясно", "верно", "известно":
			if terminal(1) {
				return "всё"
			}
		case "равно":
			if terminal(1) {
				return "всё"
			}
			switch neighbor(2) {
			case "придется", "придётся", "получится", "надо", "нужно", "буду", "будешь", "хочу", "знаю", "пойду":
				return "всё"
			}
		case "еще", "ещё":
			switch neighbor(2) {
			case "жив", "жива", "живо", "работает", "продолжается", "болит", "идет", "идёт", "спит", "существует", "думает":
				return "всё"
			}
		}
	case "замку":
		if neighbor(-1) == "к" && (neighbor(-2) == "подошёл" || neighbor(-2) == "подошел") &&
			(neighbor(-3) == "ключ" || neighbor(-3) == "не" && neighbor(-4) == "ключ") {
			return "замку́"
		}
	case "замок":
		if neighbor(1) == "на" {
			switch neighbor(2) {
			case "воротах", "двери", "калитке":
				return "замо́к"
			}
		}
		switch neighbor(-1) {
		case "средневековый", "рыцарский":
			return "за́мок"
		}
	}
	return ""
}
