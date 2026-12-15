package main

import "strings"

type cliLanguage string

func cliLanguageFromEnv(getenv func(string) string) cliLanguage {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		locale := strings.ToLower(strings.TrimSpace(getenv(key)))
		if locale == "" {
			continue
		}
		if end := strings.IndexAny(locale, "_-.@"); end != -1 {
			locale = locale[:end]
		}
		switch locale {
		case "en", "kk":
			return cliLanguage(locale)
		default:
			return "ru"
		}
	}
	return "ru"
}

func (language cliLanguage) tr(ru, en, kk string) string {
	switch language {
	case "en":
		return en
	case "kk":
		return kk
	default:
		return ru
	}
}
