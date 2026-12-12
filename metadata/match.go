package metadata

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ISBN принимает кириллическую Х в контрольной позиции ISBN-10.
func ISBN(s string) string {
	s = strings.TrimSpace(strings.ToUpper(s))
	s = strings.TrimPrefix(s, "ISBN")
	s = strings.Map(func(r rune) rune {
		switch r {
		case 'Х':
			return 'X'
		case '-', '‐', '‑', '–', '—', ':':
			return -1
		default:
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}
	}, s)
	if len(s) != 10 && len(s) != 13 {
		return ""
	}
	sum := 0
	for i, r := range s {
		n := int(r - '0')
		if r == 'X' && len(s) == 10 && i == 9 {
			n = 10
		} else if n < 0 || n > 9 {
			return ""
		}
		if len(s) == 10 {
			sum += (10 - i) * n
		} else {
			sum += (1 + 2*(i%2)) * n
		}
	}
	modulus := 10
	if len(s) == 10 {
		modulus = 11
	}
	if sum%modulus != 0 {
		return ""
	}
	return s
}

// SameISBN сопоставляет записи ISBN-10 и эквивалентного ISBN-13.
func SameISBN(a, b string) bool {
	a, b = ISBN(a), ISBN(b)
	if a == "" || b == "" {
		return false
	}
	if len(a) == len(b) {
		return a == b
	}
	if len(a) == 13 {
		a, b = b, a
	}
	return b[:12] == "978"+a[:9]
}

func normalizedWords(s string) []string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(s))
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// SameTitle сравнивает слова без учёта регистра, диакритики и пунктуации.
func SameTitle(a, b string) bool {
	words := normalizedWords(a)
	return len(words) > 0 && slices.Equal(words, normalizedWords(b))
}

// SameAuthor дополнительно допускает перестановку имени и фамилии.
func SameAuthor(a, b string) bool {
	first, second := normalizedWords(a), normalizedWords(b)
	slices.Sort(first)
	slices.Sort(second)
	return len(first) > 0 && slices.Equal(first, second)
}
