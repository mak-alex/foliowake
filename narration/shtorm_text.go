package narration

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	shtormVowels      = "аеёиоуыэюя"
	shtormAcute       = '\u0301'
	shtormPhraseLimit = 165
)

var (
	shtormRussian     = regexp.MustCompile("(?i)[а-яё́]+")
	shtormLatin       = regexp.MustCompile("[a-zA-Z]+")
	shtormDigits      = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?`)
	shtormAccentMark  = regexp.MustCompile(`\+([аеёиоуыэюя])`)
	shtormDigraphs    = strings.NewReplacer("sh", "ш", "ch", "ч", "ph", "ф", "th", "т")
	shtormLetters     = []rune("абкдефгхийклмнопкрстуввкыз")
	shtormLetterNames = strings.Fields(
		"эй би си ди и эф джи эйч ай джей кей эл эм эн оу пи кью ар эс ти ю ви дабл-ю экс уай зед",
	)
)

// ShtormWords хранит произношения слов, встречающихся в тексте одной главы.
type ShtormWords struct {
	pronunciations map[string]string
}

// LoadShtormWords извлекает из словарей только произношения слов указанного текста.
func LoadShtormWords(ctx context.Context, dictionaryDir string, chapterText []string) (*ShtormWords, error) {
	wanted := map[string]struct{}{}
	for _, text := range chapterText {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, word := range shtormRussian.FindAllString(prepareShtormText(ContextPronunciation(Passage{Text: text})), -1) {
			if !strings.ContainsRune(word, shtormAcute) && !strings.ContainsRune(strings.ToLower(word), 'ё') {
				wanted[strings.ToLower(word)] = struct{}{}
			}
		}
	}
	words := &ShtormWords{pronunciations: map[string]string{}}
	yo, err := readShtormDictionary(ctx, dictionaryDir, "yo_words.json.gz", wanted, false)
	if err != nil {
		return nil, err
	}

	// Эти формы требуют контекста; словарь ё не может выбрать их за все случаи.
	delete(yo, "все")
	delete(yo, "всем")
	candidates := map[string]struct{}{}
	for original := range wanted {
		word := original
		if replacement := yo[original]; replacement != "" {
			word = replacement
			words.pronunciations[original] = replacement
		}
		if !strings.ContainsRune(word, 'ё') && shtormCanStress(word) {
			candidates[word] = struct{}{}
		}
	}
	homographs, err := readShtormDictionary(ctx, dictionaryDir, "omographs.json.gz", candidates, true)
	if err != nil {
		return nil, err
	}
	for word := range homographs {
		delete(candidates, word)
	}
	accents, err := readShtormDictionary(ctx, dictionaryDir, "accents.json.gz", candidates, false)
	if err != nil {
		return nil, err
	}
	for original := range wanted {
		word := original
		if replacement := yo[original]; replacement != "" {
			word = replacement
		}
		if marked := accents[word]; marked != "" {
			words.pronunciations[original] = shtormAccentMark.ReplaceAllString(marked, "$1́")
		}
	}
	return words, nil
}

func shtormCanStress(word string) bool {
	vowels := 0
	for _, letter := range word {
		if strings.ContainsRune(shtormVowels, letter) {
			vowels++
			if vowels == 2 {
				return true
			}
		}
	}
	return false
}

type shtormDictionaryReader struct {
	ctx context.Context
	src io.Reader
}

func (r shtormDictionaryReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(buffer)
}

func readShtormDictionary(ctx context.Context, dir, filename string, wanted map[string]struct{}, homographs bool) (map[string]string, error) {
	if err := ctx.Err(); err != nil || len(wanted) == 0 {
		return nil, err
	}
	file, err := os.Open(filepath.Join(dir, filename))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	archive, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("словарь %s: %w", filename, err)
	}
	defer archive.Close()
	limit := &io.LimitedReader{R: archive, N: 192 << 20}
	entries, err := scanShtormDictionary(shtormDictionaryReader{ctx, limit}, wanted, homographs)
	if err == nil && limit.N == 0 {
		err = errors.New("превышен допустимый размер словаря")
	}
	if err != nil {
		return nil, fmt.Errorf("словарь %s: %w", filename, err)
	}
	return entries, nil
}

func scanShtormDictionary(source io.Reader, wanted map[string]struct{}, homographs bool) (map[string]string, error) {
	// Отказ от учёта всех имён сохраняет объём памяти пропорциональным числу слов главы.
	decoder := jsontext.NewDecoder(source, jsontext.AllowDuplicateNames(true))
	delimiter, err := decoder.ReadToken()
	if err != nil {
		return nil, err
	}
	if delimiter.Kind() != '{' {
		return nil, errors.New("ожидается словарь произношений")
	}
	result := make(map[string]string)
	var unquoted []byte
	for decoder.PeekKind() == '"' {
		raw, err := decoder.ReadValue()
		if err != nil {
			return nil, err
		}
		name := raw[1 : len(raw)-1]
		if bytes.ContainsRune(name, '\\') {
			unquoted, err = jsontext.AppendUnquote(unquoted[:0], raw)
			if err != nil {
				return nil, err
			}
			name = unquoted
		}
		if _, ok := wanted[string(name)]; !ok {
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			continue
		}
		word := string(name)
		if homographs {
			if decoder.PeekKind() != '[' {
				return nil, errors.New("ожидаются варианты произношения омографа")
			}
			if err := decoder.SkipValue(); err != nil {
				return nil, err
			}
			result[word] = ""
			continue
		}
		value, err := decoder.ReadToken()
		if err != nil {
			return nil, err
		}
		if value.Kind() != '"' {
			return nil, errors.New("ожидается произношение слова")
		}
		result[word] = value.String()
	}
	delimiter, err = decoder.ReadToken()
	if err != nil {
		return nil, err
	}
	if delimiter.Kind() != '}' {
		return nil, errors.New("ожидается конец словаря")
	}
	if _, err := decoder.ReadToken(); err != io.EOF {
		if err == nil {
			err = errors.New("лишние данные после словаря")
		}
		return nil, err
	}
	return result, nil
}

func prepareShtormText(text string) string {
	text = shtormLatin.ReplaceAllStringFunc(normalizeRussian(text), func(word string) string {
		lower := strings.ToLower(word)
		if word == strings.ToUpper(word) {
			letters := make([]string, len(lower))
			for i := range lower {
				letters[i] = shtormLetterNames[lower[i]-'a']
			}
			return strings.Join(letters, " ")
		}
		return strings.Map(func(letter rune) rune {
			if letter >= 'a' && letter <= 'z' {
				return shtormLetters[letter-'a']
			}
			return letter
		}, shtormDigraphs.Replace(lower))
	})
	return shtormDigits.ReplaceAllStringFunc(text, func(number string) string {
		whole, decimal, split := strings.Cut(strings.ReplaceAll(number, ",", "."), ".")
		value, err := strconv.Atoi(whole)
		if err != nil || value > 999_999 || len(whole) > 1 && whole[0] == '0' {
			whole = spokenDigits(whole)
		} else {
			whole = shtormNumber(value)
		}
		if split {
			return whole + " запятая " + spokenDigits(decimal)
		}
		return whole
	})
}

func spokenDigits(digits string) string {
	words := make([]string, len(digits))
	for i := range digits {
		words[i] = units[digits[i]-'0']
	}
	return strings.Join(words, " ")
}

func shtormNumber(value int) string {
	if value < 100 {
		return smallNumber(value)
	}
	if value < 1000 {
		hundreds := [...]string{"", "сто", "двести", "триста", "четыреста", "пятьсот", "шестьсот", "семьсот", "восемьсот", "девятьсот"}
		if value%100 == 0 {
			return hundreds[value/100]
		}
		return hundreds[value/100] + " " + smallNumber(value%100)
	}
	thousands := value / 1000
	head, scale := shtormNumber(thousands), "тысяч"
	if thousands%100 < 11 || thousands%100 > 14 {
		switch thousands % 10 {
		case 1:
			head, scale = strings.TrimSuffix(head, "один")+"одна", "тысяча"
		case 2:
			head, scale = strings.TrimSuffix(head, "два")+"две", "тысячи"
		case 3, 4:
			scale = "тысячи"
		}
	}
	if value%1000 == 0 {
		return head + " " + scale
	}
	return head + " " + scale + " " + shtormNumber(value%1000)
}

// Fragments нормализует текст перед делением на фрагменты для синтеза.
func (w *ShtormWords) Fragments(text string) []string {
	return w.PassageFragments(Passage{Text: text})
}

// PassageFragments applies context and reader pronunciation before dictionary lookup and splitting.
func (w *ShtormWords) PassageFragments(passage Passage) []string {
	text := shtormRussian.ReplaceAllStringFunc(prepareShtormText(ContextPronunciation(passage)), func(original string) string {
		if strings.ContainsRune(original, shtormAcute) || strings.ContainsRune(strings.ToLower(original), 'ё') {
			return original
		}
		word := w.pronunciations[strings.ToLower(original)]
		if word == "" {
			return original
		}
		return matchWordCase(original, word)
	})
	remaining := []rune(strings.Join(strings.Fields(text), " "))
	var fragments []string
	for len(remaining) > shtormPhraseLimit {
		end := shtormSplit(remaining)
		fragments = append(fragments, string(remaining[:end]))
		remaining = remaining[end:]
		if remaining[0] == ' ' {
			remaining = remaining[1:]
		}
	}
	if len(remaining) > 0 {
		fragments = append(fragments, string(remaining))
	}
	return fragments
}

func shtormSplit(text []rune) int {
	space := 0
	for i := shtormPhraseLimit; i > 0; i-- {
		if text[i] != ' ' {
			continue
		}
		if space == 0 {
			space = i
		}
		previous := i - 1
		if previous > 0 && strings.ContainsRune("»”\"", text[previous]) {
			previous--
		}
		if i >= 60 && strings.ContainsRune(".!?…;:", text[previous]) {
			return i
		}
		if i < 60 {
			break
		}
	}
	if space > 0 {
		return space
	}
	if text[shtormPhraseLimit] == shtormAcute {
		return shtormPhraseLimit - 1
	}
	return shtormPhraseLimit
}
