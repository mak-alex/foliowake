package config

import "strings"

// ValidationError preserves Russian diagnostics for existing callers and exposes the generated constraints in each interface language.
type ValidationError struct {
	messages [][3]string
}

func (e *ValidationError) Error() string { return e.Text("ru") }

func (e *ValidationError) Text(language string) string {
	index := 0
	switch language {
	case "en":
		index = 1
	case "kk":
		index = 2
	}
	messages := make([]string, len(e.messages))
	for i, entry := range e.messages {
		messages[i] = entry[index]
	}
	return strings.Join(messages, "; ")
}
