package releaseupdate

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	rateLimitedTag       = releases + "/tag/v0.4.0"
	rateLimitedNotesURL  = "https://raw.githubusercontent.com/" + repository + "/v0.4.0/CHANGELOG.md"
	rateLimitedChecksums = releases + "/download/v0.4.0/SHA256SUMS"
	rateLimitedNotes     = "- Новый выпуск.\n- Открытие книги."
)

func redirectReleaseTest(location string) *http.Response {
	result := assetResponse(http.StatusFound, "", 0)
	result.Header = http.Header{"Location": {location}}
	return result
}

func TestRateLimitedCheckCanStageTheOfficialArchive(t *testing.T) {
	expected, archive := stageFixture(t)
	const checksumCDN = "https://release-assets.githubusercontent.com/checksums?sig=test"
	const archiveCDN = "https://release-assets.githubusercontent.com/portable?sig=test"
	for _, fixture := range []struct {
		name     string
		status   int
		location string
	}{
		{"403", http.StatusForbidden, rateLimitedTag},
		{"429", http.StatusTooManyRequests, "/mak-alex/foliowake/releases/tag/v0.4.0"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			client := &http.Client{CheckRedirect: checkDownloadRedirect, Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
					t.Fatal("запрос передал данные сеанса или адрес загрузки")
				}
				switch r.URL.String() {
				case latestURL:
					return assetResponse(fixture.status, "", 0), nil
				case releases + "/latest":
					return redirectReleaseTest(fixture.location), nil
				case rateLimitedNotesURL:
					return assetResponse(http.StatusOK, "# Что нового\r\n## 0.5.0\r\nДругой выпуск\r\n## 0.4.0\r\n\x07"+rateLimitedNotes+"\r\n## 0.3.9\r\nСтарый выпуск", -1), nil
				case rateLimitedChecksums:
					return redirectReleaseTest(checksumCDN), nil
				case checksumCDN:
					return assetResponse(http.StatusOK, expected.Package.SHA256+"  "+expected.Package.Name+"\n", -1), nil
				case expected.Package.URL:
					if r.Method != http.MethodHead && r.Method != http.MethodGet || r.Header.Get("Accept-Encoding") != "identity" {
						t.Fatalf("неверный запрос архива: %s", r.Method)
					}
					return redirectReleaseTest(archiveCDN), nil
				case archiveCDN:
					if r.Method == http.MethodHead {
						return assetResponse(http.StatusOK, "", expected.Package.Size), nil
					}
					return assetResponse(http.StatusOK, string(archive), expected.Package.Size), nil
				default:
					t.Fatalf("неожиданный адрес: %s", r.URL)
					return nil, nil
				}
			})}
			offer, err := check(t.Context(), client, "0.3.9", stageTestTarget)
			if err != nil || !offer.Newer || offer.URL != rateLimitedTag || offer.Notes != rateLimitedNotes ||
				offer.Package == nil || *offer.Package != *expected.Package {
				t.Fatalf("неверные сведения о выпуске: %+v, %v", offer, err)
			}
			verified := false
			stage, err := stagePortable(t.Context(), offer, stageTestTarget, t.TempDir(),
				func(ctx context.Context, release Result, dir string) (string, error) {
					return download(ctx, client, release, stageTestTarget, dir, func(_ context.Context, path string) error {
						verified = true
						got, err := os.ReadFile(path)
						if err != nil || string(got) != string(archive) {
							t.Fatalf("проверка происхождения получила другой файл: %v", err)
						}
						return nil
					}, nil)
				}, nil)
			if err != nil || !verified {
				t.Fatalf("архив не прошёл штатную подготовку: %q, %v", stage, err)
			}
			if _, err := os.Stat(filepath.Join(stage, "foliowake")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRateLimitedCheckRejectsUntrustedMetadata(t *testing.T) {
	name, archive := portablePackage("0.4.0", stageTestTarget)
	validSHA := strings.Repeat("a", 64) + "  " + name + "\n"
	for _, tc := range []struct {
		name, current, target, location, checksum, headRedirect string
		headSize                                                int64
		wantErr                                                 bool
	}{
		{name: "same version", current: "0.4.0"},
		{name: "unsupported target"},
		{name: "no matching asset", target: stageTestTarget, checksum: strings.ReplaceAll(validSHA, name, "another.zip")},
		{name: "duplicate checksum", target: stageTestTarget, checksum: validSHA + validSHA, wantErr: true},
		{name: "invalid checksum", target: stageTestTarget, checksum: "invalid  " + name, wantErr: true},
		{name: "foreign repository", location: "https://github.com/example/project/releases/tag/v0.4.0", wantErr: true},
		{name: "foreign host", location: "https://example.invalid/mak-alex/foliowake/releases/tag/v0.4.0", wantErr: true},
		{name: "pre-release", location: rateLimitedTag + "-rc.1", wantErr: true},
		{name: "foreign asset host", target: stageTestTarget, checksum: validSHA, headRedirect: "https://example.invalid/portable.zip", wantErr: true},
		{name: "unknown archive size", target: stageTestTarget, checksum: validSHA, headSize: -1, wantErr: true},
		{name: "oversized archive", target: stageTestTarget, checksum: validSHA, headSize: maxPortableArchiveBytes + 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := tc.current
			if current == "" {
				current = "0.3.9"
			}
			location := tc.location
			if location == "" {
				location = rateLimitedTag
			}
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case latestURL:
					return assetResponse(http.StatusForbidden, "", 0), nil
				case releases + "/latest":
					return redirectReleaseTest(location), nil
				case rateLimitedNotesURL:
					if tc.current != "" {
						t.Fatal("для актуальной версии запрошено описание")
					}
					return assetResponse(http.StatusOK, "## 0.4.0\n"+rateLimitedNotes, -1), nil
				case rateLimitedChecksums:
					if tc.target == "" {
						t.Fatal("для неподдерживаемой платформы запрошен индекс архивов")
					}
					return assetResponse(http.StatusOK, tc.checksum, -1), nil
				case archive:
					if tc.headRedirect != "" {
						return redirectReleaseTest(tc.headRedirect), nil
					}
					if tc.headSize != 0 && r.Method == http.MethodHead {
						return assetResponse(http.StatusOK, "", tc.headSize), nil
					}
				}
				t.Fatalf("неожиданный адрес: %s", r.URL)
				return nil, nil
			})}
			result, err := check(t.Context(), client, current, tc.target)
			if (err != nil) != tc.wantErr || result.Package != nil {
				t.Fatalf("результат проверки: %+v, %v", result, err)
			}
			if tc.headRedirect != "" && !errors.Is(err, errDownloadRedirect) {
				t.Fatalf("редирект не отклонён по правилам скачивания: %v", err)
			}
			if !tc.wantErr && (result.URL != rateLimitedTag || result.Newer != (current != "0.4.0")) {
				t.Fatalf("потеряны сведения о стабильном выпуске: %+v", result)
			}
		})
	}
}
