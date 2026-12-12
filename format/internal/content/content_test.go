package content_test

import (
	"context"
	"errors"
	"io"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"strings"
	"testing"
)

type cancellingReader struct {
	source io.Reader
	cancel context.CancelFunc
}

func (r *cancellingReader) Read(p []byte) (int, error) {
	if len(p) > 8 {
		p = p[:8]
	}
	n, e := r.source.Read(p)
	r.cancel()
	return n, e
}

func TestStreamingReadAndXMLPreserveCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	_, e := content.ReadAll(ctx, &cancellingReader{source: strings.NewReader(strings.Repeat("x", 1000)), cancel: cancel}, 2000)
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("read cancellation: %v", e)
	}
	ctx, cancel = context.WithCancel(context.Background())
	_, e = content.XMLReader(ctx, &cancellingReader{source: strings.NewReader(`<FictionBook><body><p>value</p></body></FictionBook>`), cancel: cancel}, false)
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("XML cancellation was hidden: %v", e)
	}
}

func TestReadAndTreeBudgets(t *testing.T) {
	if _, e := content.ReadAll(context.Background(), strings.NewReader(strings.Repeat("a", 1025)), 1024); !errors.Is(e, format.ErrLimit) {
		t.Fatalf("read limit: %v", e)
	}
	raw := strings.Repeat("<section>", 130) + "x" + strings.Repeat("</section>", 130)
	if _, e := content.XML(context.Background(), []byte(raw)); !errors.Is(e, format.ErrLimit) {
		t.Fatalf("XML depth: %v", e)
	}
	if _, _, e := content.HTML(context.Background(), raw, content.HTMLPolicy{}); !errors.Is(e, format.ErrLimit) {
		t.Fatalf("HTML depth: %v", e)
	}
}

func TestSafeMarkupRetainsTextAndRejectsForgedResources(t *testing.T) {
	markup := `<p id="q" onclick="attack()">Safe <strong>bold</strong><img src="x" alt="Image"></p><a href="x">Link</a><object data="file:///etc/passwd">HIDDEN</object><form><input value="private"></form><style>HIDDEN_STYLE</style>`
	safe, blocks, e := content.HTML(context.Background(), markup, content.HTMLPolicy{Prefix: "c0", Image: func(string) string { return "https://bad.invalid/image" }, Link: func(string) string { return "javascript:attack()" }})
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"onclick", "https:", "javascript:", "HIDDEN", "<object", "<form", "<style"} {
		if strings.Contains(safe, bad) {
			t.Errorf("retained %q: %s", bad, safe)
		}
	}
	if len(blocks) == 0 || blocks[0].ID != "q" || !strings.Contains(blocks[0].Text, "Safe bold") {
		t.Fatalf("blocks: %+v", blocks)
	}
}
