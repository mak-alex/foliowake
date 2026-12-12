package source

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (transport fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestOPDSAcquisitionScopesKnownFileRedirect(t *testing.T) {
	const catalog = "https://flibusta.is/opds"
	const download = "https://flibusta.is/b/860449/fb2/opds"
	const cdn = "https://static.flibusta.is:443/b.fb2/library.860449.fb2.zip"
	const outside = "https://other.example/books/test.fb2.zip"
	browse, err := WithHTTPOrigin(t.Context(), catalog)
	if err != nil {
		t.Fatal(err)
	}
	acquisition, err := WithOPDSAcquisition(t.Context(), Definition{Kind: "opds", URL: catalog})
	if err != nil {
		t.Fatal(err)
	}
	other, err := WithOPDSAcquisition(t.Context(), Definition{Kind: "opds", URL: "https://other.example/opds"})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{cdn, "https://static.flibusta.is/b.fb2/library.860449.fb2.zip", "https://flibusta.is:443/b/860449/fb2/opds"} {
		if _, err := RequestHTTPURL(acquisition, target); err != nil {
			t.Fatalf("разрешённая доставка %s: %v", target, err)
		}
	}
	for _, target := range []string{outside, "https://static.flibusta.is:444/b.fb2/library.zip", "http://static.flibusta.is/b.fb2/library.zip", "https://static.flibusta.is.other.example/book.zip", "https://user@static.flibusta.is/book.zip"} {
		if _, err := RequestHTTPURL(acquisition, target); err == nil {
			t.Fatalf("запрос вышел за границы загрузки: %s", target)
		}
	}
	if _, err := RequestHTTPURL(other, cdn); err == nil {
		t.Fatal("чужой каталог получил доступ к хранилищу Флибусты")
	}
	calls := 0
	redirect := cdn
	client := NewHTTPClient(&http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.String() {
		case download:
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {redirect}}, Body: http.NoBody, Request: r}, nil
		case cdn:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("публикация")), Request: r}, nil
		default:
			t.Fatalf("недопустимый HTTP-запрос: %s", r.URL)
			return nil, nil
		}
	})}, time.Second)
	for _, tc := range []struct {
		browse   bool
		redirect string
		calls    int
		allowed  bool
	}{
		{false, cdn, 2, true}, {true, cdn, 1, false}, {false, outside, 1, false},
	} {
		calls, redirect = 0, tc.redirect
		ctx := acquisition
		if tc.browse {
			ctx = browse
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, download, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
		}
		if (err == nil) != tc.allowed || calls != tc.calls {
			t.Fatalf("перенаправление %s: запросов %d, ошибка %v", tc.redirect, calls, err)
		}
	}
}
