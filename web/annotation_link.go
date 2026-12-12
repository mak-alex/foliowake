package web

import (
	"encoding/hex"
	"strings"
)

// AnnotationLinkFragment преобразует ссылку приложения в безопасный фрагмент адреса читателя.
func AnnotationLinkFragment(raw string) string {
	id, ok := strings.CutPrefix(raw, "libreshelf://annotation/")
	if !ok || len(id) != 32 || strings.ToLower(id) != id {
		return ""
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	return "#annotation=" + id
}
