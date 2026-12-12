package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestAnnotationLinkFragment(t *testing.T) {
	const id = "017ba8ef30124d96834369c4fea6d1ea"
	const link = "libreshelf://annotation/" + id
	if got := AnnotationLinkFragment(link); got != "#annotation="+id {
		t.Fatalf("фрагмент ссылки: %q", got)
	}
	for _, raw := range []string{link + "?token=abc", link + "#notes", "https://annotation/" + id,
		"libreshelf://annotation:7410/" + id, "libreshelf://device/" + id, "libreshelf://annotation/%20" + id[1:]} {
		if got := AnnotationLinkFragment(raw); got != "" {
			t.Fatalf("некорректная ссылка принята: %q", raw)
		}
	}
}

func TestExportAnnotationLinkStaysOnLibraryHost(t *testing.T) {
	const id = "017ba8ef30124d96834369c4fea6d1ea"
	for _, base := range []string{"https://nas.local:17411/reader", "https://external.example/", "https://other@nas.local:17411/", "https://nas.local:17411/?token=private"} {
		query := url.Values{"annotation_base": {base}}
		r := httptest.NewRequest(http.MethodGet, "https://nas.local:17411/api/v1/annotations/export?"+query.Encode(), nil)
		want := "libreshelf://annotation/" + id
		if base == "https://nas.local:17411/reader" {
			want = base + "#annotation=" + id
		}
		if got := ExportAnnotationLink(r, id); got != want {
			t.Errorf("адрес %q: %q вместо %q", base, got, want)
		}
		if got := ExportAnnotationLink(r, id+"<"); got != "" {
			t.Errorf("некорректный идентификатор попал в ссылку: %q", got)
		}
	}
}
