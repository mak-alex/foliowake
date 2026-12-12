package book

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	latinLetters    = "abcdefghijklmnopqrstuvwxyz"
	cyrillicLetters = "абвгдеёжзийклмнопрстуфхцчшщъыьэюяәіңғүұқөһ"
	latinKeys       = "qwertyuiop[]asdfghjkl;'zxcvbnm,.`"
	cyrillicKeys    = "йцукенгшщзхъфывапролджэячсмитьбюё"
)

func SearchWords(value string) []string {
	return strings.FieldsFunc(strings.ToLower(norm.NFC.String(value)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// SearchKeyboardVariant меняет раскладку запроса, набранного целиком на одной клавиатуре.
func SearchKeyboardVariant(query string) string {
	if n := utf8.RuneCountInString(query); n < 3 || n > 256 {
		return ""
	}
	query = strings.ToLower(query)
	from, to := latinKeys, cyrillicKeys
	if strings.ContainsAny(query, cyrillicKeys) {
		from, to = to, from
	}
	input, keys := []rune(from), []rune(to)
	letters := 0
	var out strings.Builder
	for _, r := range query {
		if i := slices.Index(input, r); i >= 0 {
			out.WriteRune(keys[i])
			if unicode.IsLetter(r) {
				letters++
			}
		} else if unicode.IsLetter(r) {
			return ""
		} else {
			out.WriteRune(r)
		}
	}
	if letters < 3 {
		return ""
	}
	return out.String()
}

// SearchEditPositions ограничивает перебор тремя самыми длинными словами запроса.
func SearchEditPositions(words []string) []int {
	var positions []int
	for i, word := range words {
		n := utf8.RuneCountInString(word)
		if n >= 4 && n <= 16 && searchAlphabet(word) != "" {
			positions = append(positions, i)
		}
	}
	slices.SortStableFunc(positions, func(a, b int) int {
		return utf8.RuneCountInString(words[b]) - utf8.RuneCountInString(words[a])
	})
	return positions[:min(len(positions), 3)]
}

func searchAlphabet(word string) string {
	alphabet := latinLetters
	if strings.ContainsAny(word, cyrillicLetters) {
		alphabet = cyrillicLetters
	}
	for _, r := range word {
		if !strings.ContainsRune(alphabet, r) {
			return ""
		}
	}
	return alphabet
}

// SearchWordEdits перечисляет варианты с одной заменой, вставкой, пропуском или перестановкой.
func SearchWordEdits(word string) []string {
	runes := []rune(word)
	alphabet := searchAlphabet(word)
	if alphabet == "" {
		return nil
	}
	seen := map[string]bool{word: true}
	var out []string
	add := func(v string) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for i, r := range runes {
		before, after := string(runes[:i]), string(runes[i+1:])
		add(before + after)
		if i+1 < len(runes) {
			add(before + string(runes[i+1]) + string(r) + string(runes[i+2:]))
		}
		for _, next := range alphabet {
			add(before + string(next) + after)
			add(before + string(next) + string(runes[i:]))
		}
	}
	for _, next := range alphabet {
		add(word + string(next))
	}
	return out
}

// MetadataSearch оценивает название, автора и серию внутри одного источника.
type MetadataSearch struct {
	words  []string
	layout []string
	edits  map[int]map[string]bool
}

func NewMetadataSearch(query string) MetadataSearch {
	s := MetadataSearch{words: searchLimitWords(query), layout: searchLimitWords(SearchKeyboardVariant(query))}
	for _, i := range SearchEditPositions(s.words) {
		if s.edits == nil {
			s.edits = map[int]map[string]bool{}
		}
		changes := map[string]bool{}
		for _, word := range SearchWordEdits(s.words[i]) {
			changes[strings.ReplaceAll(word, "ё", "е")] = true
		}
		s.edits[i] = changes
	}
	return s
}

func searchLimitWords(query string) []string {
	if len(query) > 2048 {
		query = query[:2048]
	}
	words := foldedSearchWords(query)
	return words[:min(len(words), 20)]
}

func (s MetadataSearch) Rank(m Metadata) int {
	if len(s.words) == 0 {
		return 0
	}
	fields := append([]string{m.Title, m.Series}, m.Authors...)
	var tokens []string
	for _, value := range fields {
		words := foldedSearchWords(value)
		for i := 0; i+len(s.words) <= len(words); i++ {
			if slices.Equal(words[i:i+len(s.words)], s.words) {
				return 3
			}
		}
		tokens = append(tokens, words...)
	}
	missing := searchMissingWord(tokens, s.words)
	if missing == -1 {
		return 2
	}
	if len(s.layout) != 0 && searchMissingWord(tokens, s.layout) == -1 {
		return 1
	}
	if changes := s.edits[missing]; changes != nil && slices.ContainsFunc(tokens, func(v string) bool { return changes[v] }) {
		return 1
	}
	return 0
}

func foldedSearchWords(value string) []string {
	words := SearchWords(value)
	for i := range words {
		words[i] = strings.ReplaceAll(words[i], "ё", "е")
	}
	return words
}

func searchMissingWord(tokens, words []string) int {
	missing := -1
	for i, word := range words {
		if !slices.ContainsFunc(tokens, func(v string) bool { return strings.HasPrefix(v, word) }) {
			if missing != -1 {
				return -2
			}
			missing = i
		}
	}
	return missing
}
