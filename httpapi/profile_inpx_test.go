package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"libreshelf/catalog"
	"libreshelf/service"
)

func TestPrivateINPXFollowsSyncedImportsAndRevocation(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	app, err := service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()

	newDevice := func(key byte) catalog.ProfileSession {
		t.Helper()
		device, err := app.Catalog.ConnectDevice(ctx, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{key}, 32)))
		if err != nil {
			t.Fatal(err)
		}
		return device
	}
	first, second := newDevice(1), newDevice(2)
	const owner = "test-owner-token-for-inpx-download"
	const address = "192.168.45.10:7411"
	const books = "/api/v1/profile/inpx/books"
	const comics = "/api/v1/profile/inpx/comics"
	request := func(method, path, bearer string, body io.Reader, content string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, "https://"+address+path, body)
		req.RemoteAddr = "192.168.45.11:40118"
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		req.Header.Set("Content-Type", content)
		req.Header.Set("X-LibreShelf-Client", "android")
		resp := httptest.NewRecorder()
		NewMobile(app, owner).ServeHTTP(resp, req)
		return resp
	}
	upload := func(token string, book uploadedBook, duplicate bool) {
		t.Helper()
		body, content := uploadBook(t, book)
		resp := request(http.MethodPost, "/api/v1/imports/books", token, body, content)
		var value struct {
			Items    []service.ImportedBook
			Problems []string
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &value); err != nil || resp.Code != http.StatusOK ||
			len(value.Items) != 1 || len(value.Problems) != 0 || value.Items[0].Duplicate != duplicate {
			t.Fatalf("импорт: HTTP %d %s (%v)", resp.Code, resp.Body, err)
		}
	}
	readIndex := func(path, token, contains string) string {
		t.Helper()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		timer := time.NewTimer(12 * time.Second)
		defer timer.Stop()
		for {
			resp := request(http.MethodGet, path, token, nil, "")
			switch resp.Code {
			case http.StatusOK:
				if resp.Header().Get("Cache-Control") != "no-store" ||
					!strings.Contains(resp.Header().Get("Content-Disposition"), ".inpx") {
					t.Fatalf("заголовки личного индекса: %v", resp.Header())
				}
				raw := resp.Body.Bytes()
				archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
				if err != nil {
					t.Fatalf("неполный INPX: %v", err)
				}
				rows, err := archive.Open("books.inp")
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(rows)
				_ = rows.Close()
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(data), contains) {
					return string(data)
				}
			case http.StatusNotFound:
			default:
				t.Fatalf("скачивание INPX: HTTP %d %s", resp.Code, resp.Body)
			}
			select {
			case <-timer.C:
				t.Fatalf("в индексе %s нет записи %s", path, contains)
			case <-ticker.C:
			}
		}
	}

	var artifact bytes.Buffer
	archive := zip.NewWriter(&artifact)
	info, err := archive.Create("ComicInfo.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(info, "<ComicInfo><Title>PrivateComic</Title><Series>PrivateSeries</Series><Number>7A</Number></ComicInfo>"); err != nil {
		t.Fatal(err)
	}
	page, err := archive.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(page, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	alpha := uploadedBook{"PrivateAlpha.txt", "Текст первой личной книги."}
	upload(owner, uploadedBook{"SharedBook.txt", "Текст общей книги."}, false)
	upload(first.Token, alpha, false)
	upload(first.Token, alpha, true)
	upload(first.Token, uploadedBook{"fixture.cbz", artifact.String()}, false)
	upload(second.Token, uploadedBook{"PrivateBeta.txt", "Текст второй личной книги."}, false)
	firstIndex := readIndex(books+"?profile="+second.Profile.ID, first.Token, "PrivateAlpha")
	secondIndex := readIndex(books, second.Token, "PrivateBeta")
	comicIndex := readIndex(comics, first.Token, "PrivateComic")
	if strings.Count(firstIndex, "\r\n") != 1 || strings.Contains(firstIndex, "PrivateBeta") ||
		strings.Contains(secondIndex, "PrivateAlpha") || strings.Contains(firstIndex+secondIndex+comicIndex, "SharedBook") ||
		strings.Contains(firstIndex, "PrivateComic") || strings.Contains(comicIndex, "PrivateAlpha") ||
		strings.Contains(firstIndex+secondIndex+comicIndex, dir) || !strings.Contains(comicIndex, "7A") {
		t.Fatalf("недопустимые данные в личных индексах")
	}
	for token, want := range map[string]int{owner: http.StatusForbidden, "": http.StatusUnauthorized} {
		if resp := request(http.MethodGet, books, token, nil, ""); resp.Code != want {
			t.Fatalf("проверка доступа: HTTP %d вместо %d", resp.Code, want)
		}
	}
	upload(first.Token, uploadedBook{"PrivateUpdate.txt", "Текст новой личной книги."}, false)
	if updated := readIndex(books, first.Token, "PrivateUpdate"); strings.Count(updated, "\r\n") != 2 {
		t.Fatal("повторный импорт создал дубль или пропала запись")
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := service.New(ctx, service.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	app = restarted
	readIndex(books, first.Token, "PrivateUpdate")
	if err := app.Catalog.RevokeDeviceProfile(ctx, first.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if resp := request(http.MethodGet, books, first.Token, nil, ""); resp.Code != http.StatusUnauthorized {
		t.Fatalf("отозванный профиль скачал индекс: HTTP %d", resp.Code)
	}
	if after := readIndex(books, second.Token, "PrivateBeta"); after != secondIndex {
		t.Fatal("данные другого профиля изменились при отзыве")
	}
	guestAddress := "192.168.45.10:7410"
	guest := httptest.NewRequest(http.MethodGet, "http://"+guestAddress+books, nil)
	guest.RemoteAddr = "192.168.45.11:40118"
	rec := httptest.NewRecorder()
	NewLANReader(app, netip.MustParseAddrPort(guestAddress), netip.MustParsePrefix("192.168.45.0/24"), "").ServeHTTP(rec, guest)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("маршрут личного индекса открыт гостю: HTTP %d", rec.Code)
	}
}
