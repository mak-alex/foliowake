package tui

import (
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var numberPrinters = map[string]*message.Printer{
	"ru": message.NewPrinter(language.Russian),
	"en": message.NewPrinter(language.English),
	"kk": message.NewPrinter(language.Kazakh),
}

func (m *model) formatNumbers(format string, args ...any) string {
	return numberPrinters[m.tr("ru", "en", "kk")].Sprintf(format, args...)
}
