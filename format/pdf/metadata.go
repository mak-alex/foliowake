package pdf

import (
	"libreshelf/book"
	"libreshelf/format/internal/content"
	"regexp"
	"strings"
	"unicode"
)

const metadataPages = 4

var (
	catalogLabel = regexp.MustCompile(`^([А-ЯЁ][0-9]{1,3}) (.+)$`)
	imprintLine  = regexp.MustCompile(`^(.{3,340})\. — [^:]{1,40}: [^,]{1,80}, (19|20)[0-9]{2}\. — [0-9]{1,5} с\.`)
	imprintISBN  = regexp.MustCompile(`\bISBN +97[89]-[0-9-]{10,20}\b`)
	personWord   = regexp.MustCompile(`^\p{Lu}[\p{L}-]{1,48}$`)
	ageRating    = regexp.MustCompile(`^(0|6|12|16|18)\+(\s|\(|$)`)
)

func applyPrintedImprint(metadata book.Metadata, filename, text string) book.Metadata {
	printed := printedImprint(text)
	if metadata.Title == "" {
		metadata.Title = printed.Title
		if metadata.Title == "" {
			metadata.Title = content.FileTitle(filename)
		}
	}
	if len(metadata.Authors) == 0 {
		metadata.Authors = printed.Authors
	}
	if metadata.Language == "" {
		metadata.Language = printed.Language
	}
	if metadata.Description == "" {
		metadata.Description = printed.Description
	}
	return metadata
}

// printedImprint сопоставляет издательскую запись с заглавием и именем на предыдущей странице.
func printedImprint(text string) book.Metadata {
	pages := strings.SplitN(text, "\f", metadataPages+1)
	for i := 1; i < min(len(pages), metadataPages); i++ {
		page := pages[i]
		if !strings.Contains(page, "ББК") || !strings.Contains(page, "УДК") || !imprintISBN.MatchString(page) {
			continue
		}
		metadata := book.Metadata{}
		notice := strings.ToLower(strings.Join(strings.Fields(page), " "))
		if strings.Contains(notice, "издание на русском языке") || strings.Contains(notice, "перевод на русский язык") {
			metadata.Language = "ru"
		}
		var lines []string
		for _, line := range strings.Split(page, "\n") {
			if normalized := strings.Join(strings.Fields(line), " "); normalized != "" {
				lines = append(lines, normalized)
			}
		}
		titlePage := lettersAndDigits(pages[i-1])
		for j := 1; j < len(lines); j++ {
			label := catalogLabel.FindStringSubmatch(lines[j])
			if len(label) == 0 {
				continue
			}
			words := strings.Fields(lines[j-1])
			if len(words) != 2 || !personWord.MatchString(words[0]) || !personWord.MatchString(words[1]) {
				continue
			}
			name := words[1] + " " + words[0]
			if !containsTitlePageLine(pages[i-1], name) {
				continue
			}
			entry := strings.TrimLeftFunc(label[2], unicode.IsControl)
			for _, next := range lines[j+1 : min(j+6, len(lines))] {
				if strings.Contains(entry, ". — ") || len(entry) > 800 {
					break
				}
				entry = joinPrintedLine(entry, next)
			}
			imprint := imprintLine.FindStringSubmatch(entry)
			if len(imprint) == 0 {
				continue
			}
			mainTitle, _, _ := strings.Cut(imprint[1], ":")
			if normalized := lettersAndDigits(mainTitle); len([]rune(normalized)) >= 5 && strings.Contains(titlePage, normalized) {
				metadata.Title = imprint[1]
				metadata.Authors = []string{name}
				metadata.Description = printedDescription(lines[j+1:])
				return metadata
			}
		}
		if metadata.Language != "" {
			return metadata
		}
	}
	return book.Metadata{}
}

func printedDescription(lines []string) string {
	var description string
	isbn := false
	for _, line := range lines {
		if !isbn {
			isbn = strings.HasPrefix(line, "ISBN ") && imprintISBN.MatchString(line)
			continue
		}
		if ageRating.MatchString(line) {
			if len(strings.Fields(description)) >= 10 && strings.HasSuffix(description, ".") {
				return description
			}
			break
		}
		if strings.HasPrefix(line, "ISBN ") || strings.HasPrefix(line, "ББК ") || strings.HasPrefix(line, "УДК ") ||
			strings.HasPrefix(line, "©") || len(description)+len(line) > 4096 {
			break
		}
		description = joinPrintedLine(description, line)
	}
	return ""
}

func joinPrintedLine(previous, next string) string {
	if previous == "" {
		return next
	}
	for _, first := range next {
		if strings.HasSuffix(previous, "-") && unicode.IsLower(first) {
			return strings.TrimSuffix(previous, "-") + next
		}
		break
	}
	return previous + " " + next
}

func containsTitlePageLine(page, value string) bool {
	for _, line := range strings.Split(page, "\n") {
		if strings.EqualFold(strings.Join(strings.Fields(line), " "), value) {
			return true
		}
	}
	return false
}

func lettersAndDigits(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}
