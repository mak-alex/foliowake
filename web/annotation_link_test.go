package web

import "testing"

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
