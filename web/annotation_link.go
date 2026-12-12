package web

import (
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
)

const annotationLinkPrefix = "libreshelf://annotation/"

// AnnotationLinkFragment преобразует ссылку приложения в безопасный фрагмент адреса читателя.
func AnnotationLinkFragment(raw string) string {
	id, ok := strings.CutPrefix(raw, annotationLinkPrefix)
	if !ok || len(id) != 32 || strings.ToLower(id) != id {
		return ""
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	return "#annotation=" + id
}

// ExportAnnotationLink сохраняет адрес браузера только для того же хоста.
func ExportAnnotationLink(r *http.Request, id string) string {
	native := annotationLinkPrefix + id
	fragment := AnnotationLinkFragment(native)
	if fragment == "" {
		return ""
	}
	base, err := url.Parse(r.URL.Query().Get("annotation_base"))
	if err != nil || base.Scheme != "http" && base.Scheme != "https" || base.Host == "" ||
		!strings.EqualFold(base.Host, r.Host) || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return native
	}
	base.Fragment = fragment[1:]
	return base.String()
}
