package narration

import (
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"libreshelf/book"
)

// Passage разделяет исходный фрагмент и соседний текст, который нужен только для выбора подачи.
type Passage struct {
	Text          string
	Before, After string
	ParagraphEnd  bool

	ContentID      string
	Pronunciations []book.Pronunciation
}

type utterance struct {
	Text    string
	Style   string
	Gender  string
	Speaker string
	PauseMS int
}

var (
	calendarDate  = regexp.MustCompile(`\b([0-3]?[0-9])[./]([01]?[0-9])[./](19[0-9]{2}|20[0-9]{2})\b`)
	abbreviations = regexp.MustCompile(`(?i)\b[0-9]+(?:[.,][0-9]+)?[ \x{00a0}]*%|т\.\s*[дпке]\.|№\s*`)
	commentSpeech = regexp.MustCompile(`(?i)^(?:(?:тихо|громко|сердито|испуганно|весело|еле слышно)\s+)?(?:[а-яё]+\s+)?(ответил[аи]?|сказал[аи]?|спросил[аи]?|прошептал[аи]?|воскликнул[аи]?|крикнул[аи]?|пробормотал[аи]?|добавил[аи]?|возразил[аи]?|продолжил[аи]?|засмеял(?:ась|ся)|рассмеял(?:ась|ся)|произн[её]с(?:ла)?)(?:[.,:;!?\s]|$)`)
	properName    = regexp.MustCompile(`[А-ЯЁ][а-яё]{1,28}`)
)

var months = []string{"", "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}
var days = []string{"", "первое", "второе", "третье", "четвёртое", "пятое", "шестое", "седьмое", "восьмое", "девятое", "десятое", "одиннадцатое", "двенадцатое", "тринадцатое", "четырнадцатое", "пятнадцатое", "шестнадцатое", "семнадцатое", "восемнадцатое", "девятнадцатое", "двадцатое", "двадцать первое", "двадцать второе", "двадцать третье", "двадцать четвёртое", "двадцать пятое", "двадцать шестое", "двадцать седьмое", "двадцать восьмое", "двадцать девятое", "тридцатое", "тридцать первое"}
var units = []string{"ноль", "один", "два", "три", "четыре", "пять", "шесть", "семь", "восемь", "девять", "десять", "одиннадцать", "двенадцать", "тринадцать", "четырнадцать", "пятнадцать", "шестнадцать", "семнадцать", "восемнадцать", "девятнадцать"}
var tens = []string{"", "", "двадцать", "тридцать", "сорок", "пятьдесят", "шестьдесят", "семьдесят", "восемьдесят", "девяносто"}
var ordinalYears = []string{"", "первого", "второго", "третьего", "четвёртого", "пятого", "шестого", "седьмого", "восьмого", "девятого", "десятого", "одиннадцатого", "двенадцатого", "тринадцатого", "четырнадцатого", "пятнадцатого", "шестнадцатого", "семнадцатого", "восемнадцатого", "девятнадцатого"}
var ordinalTens = []string{"", "", "двадцатого", "тридцатого", "сорокового", "пятидесятого", "шестидесятого", "семидесятого", "восьмидесятого", "девяностого"}

func normalizeRussian(text string) string {
	text = norm.NFC.String(text)
	text = rewriteSpeech(text, calendarDate, func(before, date string) string {
		parts := calendarDate.FindStringSubmatch(date)
		day, _ := strconv.Atoi(parts[1])
		month, _ := strconv.Atoi(parts[2])
		year, _ := strconv.Atoi(parts[3])
		if day < 1 || day > 31 || month < 1 || month > 12 || time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Day() != day {
			return date
		}
		word := days[day]
		context := strings.Fields(strings.ToLower(before))
		if len(context) > 0 {
			switch strings.Trim(context[len(context)-1], "«„(") {
			case "до", "с", "от", "после", "около", "позднее", "ранее":
				word = russianDayCase(word, "ого", "его")
			case "к", "благодаря":
				word = russianDayCase(word, "ому", "ему")
			}
		}
		return word + " " + months[month] + " " + russianYear(year) + " года"
	})
	return rewriteSpeech(text, abbreviations, func(before, word string) string {
		if strings.HasSuffix(word, "%") {
			digits := strings.TrimSpace(strings.TrimSuffix(word, "%"))
			value, err := strconv.Atoi(digits)
			if err != nil || value < 0 || value > 99 || strconv.Itoa(value) != digits {
				return word
			}
			form := "процентов"
			if value%100 < 11 || value%100 > 14 {
				switch value % 10 {
				case 1:
					form = "процент"
				case 2, 3, 4:
					form = "процента"
				}
			}
			return smallNumber(value) + " " + form
		}
		if previous, _ := utf8.DecodeLastRuneInString(before); unicode.IsLetter(previous) {
			return word
		}
		switch strings.Join(strings.Fields(strings.ToLower(word)), "") {
		case "т.д.":
			return "так далее"
		case "т.п.":
			return "тому подобное"
		case "т.к.":
			return "так как"
		case "т.е.":
			return "то есть"
		case "№":
			return "номер "
		default:
			return word
		}
	})
}

func rewriteSpeech(text string, pattern *regexp.Regexp, replace func(string, string) string) string {
	var out strings.Builder
	previous := 0
	for _, match := range pattern.FindAllStringIndex(text, -1) {
		out.WriteString(text[previous:match[0]])
		out.WriteString(replace(text[:match[0]], text[match[0]:match[1]]))
		previous = match[1]
	}
	out.WriteString(text[previous:])
	return out.String()
}

func russianDayCase(day, hard, soft string) string {
	if strings.HasSuffix(day, "третье") {
		return strings.TrimSuffix(day, "е") + soft
	}
	return strings.TrimSuffix(day, "ое") + hard
}

func russianYear(year int) string {
	if year == 2000 {
		return "двухтысячного"
	}
	if year == 1900 {
		return "тысяча девятисотого"
	}
	prefix := "две тысячи "
	if year < 2000 {
		prefix = "тысяча девятьсот "
	}
	rest := year % 100
	if rest < 20 {
		return prefix + ordinalYears[rest]
	}
	if rest%10 == 0 {
		return prefix + ordinalTens[rest/10]
	}
	return prefix + tens[rest/10] + " " + ordinalYears[rest%10]
}

func smallNumber(value int) string {
	if value < 20 {
		return units[value]
	}
	if value%10 == 0 {
		return tens[value/10]
	}
	return tens[value/10] + " " + units[value%10]
}

func narrationPlan(passage Passage, language string) []utterance {
	if language != "ru" {
		text := strings.Join(strings.Fields(passage.Text), " ")
		return []utterance{{Text: text, PauseMS: boundaryPause(text, passage.ParagraphEnd)}}
	}
	text := strings.TrimSpace(passage.Text)
	// Тире является границей реплики в начале фразы или после знака препинания.
	parts := []string{}
	dialogue := []bool{}
	start, inDialogue := 0, false
	var previous rune
	for index, char := range text {
		if char == '—' && (previous == 0 || strings.ContainsRune(".,?!…»", previous)) && len(parts) < 4 {
			if prefix := strings.TrimSpace(text[start:index]); prefix != "" {
				parts, dialogue = append(parts, prefix), append(dialogue, inDialogue)
			}
			start = index + len("—")
			inDialogue = commentSpeech.FindStringIndex(strings.TrimSpace(text[start:])) == nil
		}
		if !unicode.IsSpace(char) {
			previous = char
		}
	}
	if tail := strings.TrimSpace(text[start:]); tail != "" {
		parts, dialogue = append(parts, tail), append(dialogue, inDialogue)
	}
	result := make([]utterance, 0, len(parts))
	cursor := 0
	for i, part := range parts {
		start := cursor + strings.Index(text[cursor:], part)
		cursor = start + len(part)
		context := Passage{Text: part, Before: passage.Before + text[:start], After: text[cursor:] + passage.After,
			ContentID: passage.ContentID, Pronunciations: passage.Pronunciations}
		end := i == len(parts)-1
		pause := boundaryPause(part, end && passage.ParagraphEnd)
		spoken := utterance{Text: normalizeRussian(strings.Join(strings.Fields(ContextPronunciation(context)), " ")), PauseMS: pause}
		if dialogue[i] {
			cue := ""
			if !end && !dialogue[i+1] {
				cue = parts[i+1]
			} else if end {
				cue = strings.TrimLeft(passage.After, " \t\n—–")
			}
			if cue == "" && i == 0 && !strings.Contains(part, "—") {
				before := strings.TrimSpace(passage.Before)
				if strings.HasSuffix(before, ":") {
					cue = strings.TrimLeft(before[strings.LastIndexAny(strings.TrimSuffix(before, ":"), ".!?…")+1:], " \t\n—–")
				}
			}
			spoken.Style, spoken.Gender, spoken.Speaker = speechCue(part, cue)
			spoken.PauseMS = max(pause, 220)
		}
		result = append(result, spoken)
	}
	return result
}

func speechCue(line, cue string) (style, gender, speaker string) {
	parts := commentSpeech.FindStringSubmatch(cue)
	if len(parts) > 0 {
		for _, name := range properName.FindAllString(cue, 2) {
			if !commentSpeech.MatchString(name) && name != "Он" && name != "Она" && name != "Они" && name != "Тихо" && name != "Громко" {
				speaker = name
				break
			}
		}
		verb := strings.ToLower(parts[1])
		switch {
		case strings.HasSuffix(verb, "ла"), strings.HasSuffix(verb, "лась"):
			gender = "female"
		case strings.HasSuffix(verb, "л"), strings.HasSuffix(verb, "лся"), strings.HasSuffix(verb, "нёс"), strings.HasSuffix(verb, "нес"):
			gender = "male"
		}
		switch {
		case strings.HasPrefix(verb, "прошептал"):
			return "whisper", gender, speaker
		case strings.Contains(verb, "смеял"):
			return "laughing", gender, speaker
		case strings.HasPrefix(verb, "воскликнул"), strings.HasPrefix(verb, "крикнул"):
			return "surprise", gender, speaker
		}
	}
	if strings.HasSuffix(strings.TrimRight(line, "»\" "), "!") {
		style = "surprise"
	}
	return
}

func boundaryPause(text string, paragraph bool) int {
	if paragraph {
		return 365
	}
	last, _ := utf8.DecodeLastRuneInString(strings.TrimRight(text, " »\"’”"))
	switch last {
	case '…':
		return 315
	case '.', '!', '?':
		return 185
	case ':', ';':
		return 125
	default:
		return 60
	}
}

func narratorVoice(preferred Voice, available []Voice, fragment utterance) string {
	id := preferred.ID
	mode, voice, _ := strings.Cut(id, ":")
	if mode == "mat" && strings.Contains(voice, "-") {
		return id
	}
	if fragment.Gender != "" && (fragment.Speaker != "" || preferred.Gender != "" && fragment.Gender != preferred.Gender) {
		var candidates []string
		for _, candidate := range available {
			if candidate.Model == preferred.Model && candidate.Language == preferred.Language && candidate.Gender == fragment.Gender &&
				!strings.Contains(strings.TrimPrefix(candidate.ID, mode+":"), "-") {
				candidates = append(candidates, candidate.ID)
			}
		}
		if len(candidates) > 0 {
			hash := fnv.New32a()
			_, _ = hash.Write([]byte(fragment.Speaker))
			id = candidates[hash.Sum32()%uint32(len(candidates))]
		}
	}
	if mode == "mat" && fragment.Style != "" {
		id += "-" + fragment.Style
	}
	return id
}
