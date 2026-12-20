package book

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ComicSeriesAlias struct {
	Variant string `json:"variant"`
	Series  string `json:"series"`
}

// Comic series alias validation errors retain the existing diagnostic text.
var (
	ErrComicSeriesAliasLimit     = errors.New("для источника допускается до 64 вариантов названий серий")
	ErrComicSeriesAliasName      = errors.New("укажите вариант и название серии, до 128 символов каждое")
	ErrComicSeriesAliasAmbiguous = errors.New("вариант названия или написание основной серии повторяется неоднозначно")
	ErrComicSeriesAliasTarget    = errors.New("основное название не может одновременно быть вариантом")
)

// ValidateComicSeriesAliases принимает только однозначные соответствия полных названий.
func ValidateComicSeriesAliases(rules []ComicSeriesAlias) error {
	if len(rules) > 64 {
		return ErrComicSeriesAliasLimit
	}
	variants := make(map[string]bool, len(rules))
	targets := make(map[string]string, len(rules))
	for _, rule := range rules {
		for _, name := range []string{rule.Variant, rule.Series} {
			if name != strings.TrimSpace(name) || utf8.RuneCountInString(name) > 128 ||
				strings.Contains(name, "=>") || strings.ContainsFunc(name, unicode.IsControl) || ComicSeriesNameKey(name) == "" {
				return ErrComicSeriesAliasName
			}
		}
		variant, target := ComicSeriesNameKey(rule.Variant), ComicSeriesNameKey(rule.Series)
		if variants[variant] || (targets[target] != "" && targets[target] != rule.Series) {
			return ErrComicSeriesAliasAmbiguous
		}
		variants[variant], targets[target] = true, rule.Series
	}
	for _, rule := range rules {
		if rule.Variant != rule.Series && targets[ComicSeriesNameKey(rule.Variant)] != "" {
			return ErrComicSeriesAliasTarget
		}
	}
	return nil
}

func CompileComicSeriesAliases(rules []ComicSeriesAlias) map[string]string {
	if len(rules) == 0 {
		return nil
	}
	aliases := make(map[string]string, len(rules))
	for _, rule := range rules {
		aliases[ComicSeriesNameKey(rule.Variant)] = rule.Series
	}
	return aliases
}
