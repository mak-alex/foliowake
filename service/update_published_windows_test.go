package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/internal/releaseupdate"
)

type windowsPublishedUpdateTransport struct {
	http.RoundTripper
}

func (transport windowsPublishedUpdateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const releases = "https://github.com/mak-alex/foliowake/releases"
	// Фиксируем пару выпусков для повторного прогона после выхода следующих версий.
	switch r.URL.String() {
	case "https://api.github.com/repos/mak-alex/foliowake/releases/latest":
		return &http.Response{StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
	case releases + "/latest":
		return &http.Response{StatusCode: http.StatusFound, Body: http.NoBody,
			Header: http.Header{"Location": {releases + "/tag/v0.3.5"}}}, nil
	default:
		return transport.RoundTripper.RoundTrip(r)
	}
}

func TestWindowsPublishedPortableUpdate(t *testing.T) {
	packages := os.Getenv("FOLIOWAKE_PUBLISHED_WINDOWS_BASELINE")
	if packages == "" {
		t.Skip("требуется распакованный официальный ZIP 0.3.4")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	root, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := "windows-" + runtime.GOARCH
	oldName, newName := "foliowake-0.3.4-"+target, "foliowake-0.3.5-"+target
	install := filepath.Join(root, oldName)
	if err := os.CopyFS(install, os.DirFS(filepath.Join(packages, oldName))); err != nil {
		t.Fatal(err)
	}
	cliName := PortableUpdateExecutableName()
	previous := filepath.Join(install, cliName)
	profile := filepath.Join(install, "test profile")
	run := func(binary string, args ...string) []byte {
		t.Helper()
		output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", filepath.Base(binary), args, err, output)
		}
		return output
	}
	binaryHash := func(path string) []byte {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		hash := sha256.New()
		if _, err := io.Copy(hash, file); err != nil {
			t.Fatal(err)
		}
		return hash.Sum(nil)
	}
	if got := strings.TrimSpace(string(run(previous, "version"))); got != "Foliowake 0.3.4" {
		t.Fatal(got)
	}
	fixture, originalPath, original := seedPublishedWindowsProfile(t, run, previous, profile)
	assertPublishedWindowsProfile(t, run, previous, profile, fixture)
	before := map[string][]byte{}
	for _, name := range []string{"catalog.sqlite", "settings.json"} {
		before[name] = readUpdateRecoveryTestFile(t, filepath.Join(profile, name))
	}
	previousHash := binaryHash(previous)

	defaultTransport := http.DefaultTransport
	http.DefaultTransport = windowsPublishedUpdateTransport{defaultTransport}
	defer func() { http.DefaultTransport = defaultTransport }()
	release, err := releaseupdate.Check(ctx, "0.3.4")
	if err != nil {
		t.Fatal(err)
	}
	if !release.Newer || release.Version != "0.3.5" || release.Notes == "" || release.Package == nil ||
		release.Package.Name != newName+".zip" {
		t.Fatalf("неверный опубликованный выпуск: %+v", release)
	}
	result, err := activatePortableUpdate(ctx, install, profile, "0.3.4", release, releaseupdate.StageVerified)
	if err != nil {
		t.Fatal(err)
	}
	if result.Install != filepath.Join(root, newName) || result.PreviousInstall != install || result.RecoveryProfile == "" {
		t.Fatalf("неверные пути обновления: %+v", result)
	}
	for name, contents := range before {
		if !bytes.Equal(contents, readUpdateRecoveryTestFile(t, filepath.Join(profile, name))) {
			t.Fatalf("профиль изменился до первого запуска нового выпуска: %s", name)
		}
	}
	if !bytes.Equal(previousHash, binaryHash(previous)) {
		t.Fatal("прежний исполняемый файл изменился")
	}

	next := filepath.Join(result.Install, cliName)
	if got := strings.TrimSpace(string(run(next, "version"))); got != "Foliowake 0.3.5" {
		t.Fatal(got)
	}
	run(next, "verify", "--data", profile)
	assertPublishedWindowsProfile(t, run, next, profile, fixture)
	assertPublishedWindowsProfile(t, run, next, profile, fixture)
	if err := os.Rename(profile, filepath.Join(root, "upgraded profile")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(profile, os.DirFS(result.RecoveryProfile)); err != nil {
		t.Fatal(err)
	}
	run(previous, "verify", "--data", profile)
	assertPublishedWindowsProfile(t, run, previous, profile, fixture)
	if !bytes.Equal(readUpdateRecoveryTestFile(t, originalPath), original) {
		t.Fatal("исходный файл книги изменился")
	}
	t.Logf("%s: официальный 0.3.4 → 0.3.5, повторное открытие и откат сохранили книгу, позицию, заметку, полку и настройки", target)
}

func seedPublishedWindowsProfile(t *testing.T, run func(string, ...string) []byte, binary, profile string) (backupPayload, string, []byte) {
	t.Helper()
	dir := t.TempDir()
	originalPath := filepath.Join(dir, "Книга для проверки обновления.txt")
	original := []byte("Проверка обновления\n\nЭтот абзац сохранится после обновления.\n")
	if err := os.WriteFile(originalPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed")
	run(binary, "import", "--data", seed, "--path", originalPath)
	var list struct {
		Items []catalog.Record `json:"items"`
	}
	if err := json.Unmarshal(run(binary, "list", "--data", seed), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("исходный выпуск не прочитал проверочную книгу: %d (%v)", len(list.Items), err)
	}
	var settings config.Config
	if err := json.Unmarshal(readUpdateRecoveryTestFile(t, filepath.Join(seed, "settings.json")), &settings); err != nil {
		t.Fatal(err)
	}
	settings.Appearance.Theme = "sepia"
	settings.Appearance.Language = "en"
	settings.Reader.FontSize = 29

	record := list.Items[0]
	position := book.Position{
		ContentID: fmt.Sprintf("sha256:%x", sha256.Sum256(original)),
		Block:     1,
		Offset:    4,
		Fraction:  0.625,
	}
	savedAt := time.Now().UnixMilli()
	record.State = catalog.State{Status: "reading", Favorite: true, Rating: 4, Position: position, UpdatedAt: savedAt}
	note := catalog.Annotation{
		ID: catalog.NewID(), BookID: record.ID, BookTitle: record.Metadata.Title,
		Kind: "note", Title: "Проверка обновления", Text: "Заметка из старого профиля",
		Position: position, Tags: []string{"проверка"}, CreatedAt: savedAt, UpdatedAt: savedAt,
	}
	shelf := catalog.Collection{ID: catalog.NewID(), Name: "Полка прежнего профиля", CreatedAt: savedAt}
	fixture := backupPayload{
		Settings: settings,
		Catalog: catalog.PersonalData{
			Books:       []catalog.Record{record},
			Annotations: []catalog.Annotation{note},
			Collections: []catalog.Collection{shelf},
			Members:     []catalog.Membership{{CollectionID: shelf.ID, BookID: record.ID}},
		},
	}
	payload, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	backup, err := json.Marshal(backupEnvelope{Version: backupVersion, SHA256: fmt.Sprintf("%x", sha256.Sum256(payload)), Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "seed.json")
	if err := os.WriteFile(path, backup, 0600); err != nil {
		t.Fatal(err)
	}
	run(binary, "restore", "--data", profile, "--from", path)
	return fixture, originalPath, original
}

func assertPublishedWindowsProfile(t *testing.T, run func(string, ...string) []byte, binary, profile string, fixture backupPayload) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "profile.json")
	run(binary, "backup", "--data", profile, "--output", path)
	actual, err := decodeBackup(t.Context(), bytes.NewReader(readUpdateRecoveryTestFile(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	want := fixture.Catalog
	got := actual.Catalog
	if len(got.Books) != 1 || len(got.Annotations) != 1 || len(got.Collections) != 1 || len(got.Members) != 1 {
		t.Fatalf("неполный профиль: книг %d, заметок %d, полок %d, связей %d",
			len(got.Books), len(got.Annotations), len(got.Collections), len(got.Members))
	}
	record, expected := got.Books[0], want.Books[0]
	if record.ID != expected.ID || record.Metadata.Title != expected.Metadata.Title || record.Location.Path != expected.Location.Path ||
		record.State.Favorite != expected.State.Favorite || record.State.Status != expected.State.Status ||
		record.State.Rating != expected.State.Rating || record.State.Position != expected.State.Position {
		t.Fatalf("книга или прогресс изменились: %s %+v", record.ID, record.State)
	}
	note, expectedNote := got.Annotations[0], want.Annotations[0]
	if note.ID != expectedNote.ID || note.BookID != expectedNote.BookID || note.Kind != expectedNote.Kind ||
		note.Text != expectedNote.Text || note.Title != expectedNote.Title || note.Position != expectedNote.Position ||
		!slices.Equal(note.Tags, expectedNote.Tags) {
		t.Fatalf("заметка изменилась: %+v", note)
	}
	if got.Collections[0].ID != want.Collections[0].ID || got.Collections[0].Name != want.Collections[0].Name ||
		got.Members[0] != want.Members[0] {
		t.Fatalf("полка или принадлежность книги изменились: %+v %+v", got.Collections, got.Members)
	}
	if actual.Settings.Appearance.Theme != fixture.Settings.Appearance.Theme ||
		actual.Settings.Appearance.Language != fixture.Settings.Appearance.Language ||
		actual.Settings.Reader.FontSize != fixture.Settings.Reader.FontSize {
		t.Fatal("тема, язык или размер шрифта изменились")
	}
}
