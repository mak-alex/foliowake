package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/internal/releaseupdate"
	"libreshelf/source"
)

func TestPortableUpdateSettingsPath(t *testing.T) {
	profile := t.TempDir()
	standard := filepath.Join(profile, "settings.json")
	if err := os.WriteFile(standard, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", standard} {
		if err := CheckPortableUpdateSettingsPath(profile, path); err != nil {
			t.Fatalf("штатный конфиг отклонён: %v", err)
		}
	}
	alias := filepath.Join(profile, "Settings.json")
	link := alias
	if _, err := os.Lstat(alias); err == nil {
		if runtime.GOOS == "windows" {
			if err := CheckPortableUpdateSettingsPath(profile, alias); err != nil {
				t.Fatalf("тот же файл с другим регистром отклонён: %v", err)
			}
		}
		link = filepath.Join(profile, "alternate.json")
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, []byte("{\"sources\":[]}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckPortableUpdateSettingsPath(profile, link); err == nil {
		t.Fatal("принят другой файл настроек")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(standard, link); err != nil {
		t.Logf("символические ссылки недоступны: %v", err)
		return
	}
	if err := CheckPortableUpdateSettingsPath(profile, link); err == nil {
		t.Fatal("принята абсолютная ссылка на файл настроек")
	}
}

func TestPortableUpdatePublishesBesideInstallWithNestedProfile(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("требуется переносимая сборка")
	}
	ctx := t.Context()
	parent, err := realUpdateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(parent, "current")
	writePortableActivationFixture(t, current, Version, "previous binary")
	profile := filepath.Join(current, "personal", "profile")
	app, err := New(ctx, Options{DataDir: profile})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	epub, err := app.ImportBook(ctx, "Alder.epub", bytes.NewReader(portableUpdateEPUB(t)))
	if err != nil {
		t.Fatal(err)
	}
	txt, err := app.ImportBook(ctx, "Ash.txt", strings.NewReader("A note for the forest walk."))
	if err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, epub.ID, catalog.Annotation{
		Kind: "note", Text: "Заметка у дуба", Position: book.Position{Offset: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := app.Settings.Snapshot()
	if err := app.CheckPortableUpdateLayout(current); err != nil {
		t.Fatalf("вложенный профиль отклонён до установки: %v", err)
	}
	conflicts := []struct {
		source source.Definition
		reason string
	}{
		{source.Definition{ID: "overlap", Kind: "files", Enabled: true, Path: parent, Recursive: true}, "охватывает каталог установки"},
		{source.Definition{ID: "inpx-overlap", Kind: "inpx", Enabled: true, Path: filepath.Join(profile, "library.inpx"), ArchiveRoot: parent}, "охватывает каталог установки"},
		{source.Definition{ID: "outside-profile", Kind: "files", Enabled: true, Path: filepath.Join(current, "personal")}, "вне защищённого профиля"},
	}
	for _, conflict := range conflicts {
		if err := app.Settings.Update(func(c *config.Config) error {
			c.Sources = append(append([]source.Definition(nil), cfg.Sources...), conflict.source)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := app.CheckPortableUpdateLayout(current); err == nil || !strings.Contains(err.Error(), conflict.reason) {
			t.Fatalf("пересечение не обнаружено до установки: %v", err)
		}
	}
	if err := app.Settings.Update(func(c *config.Config) error {
		c.Sources = cfg.Sources
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release := portableActivationRelease()
	publishedName := "foliowake-" + release.Version + "-" + runtime.GOOS + "-" + runtime.GOARCH
	stageReached := errors.New("подготовка выпуска")
	_, err = preparePortableUpdate(ctx, current, profile, func(context.Context, string) (string, error) {
		return "", stageReached
	})
	if !errors.Is(err, stageReached) {
		t.Fatalf("настольная подготовка не дошла до выпуска: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	settings := readUpdateRecoveryTestFile(t, filepath.Join(profile, "settings.json"))
	nativeCLI := buildPortableProbe(t)
	result, err := activatePortableUpdate(ctx, current, profile, Version, release, func(_ context.Context, _ releaseupdate.Result, staging string) (string, error) {
		candidate := filepath.Join(staging, publishedName)
		writePortableActivationFixture(t, candidate, release.Version, string(nativeCLI))
		return candidate, nil
	})
	if err != nil || result.Install != filepath.Join(parent, publishedName) || result.PreviousInstall != current || result.RecoveryProfile == "" {
		t.Fatalf("неверный путь новой сборки или снимка: %+v %v", result, err)
	}
	if got := readUpdateRecoveryTestFile(t, filepath.Join(current, PortableUpdateExecutableName())); string(got) != "previous binary" {
		t.Fatal("прежний бинарный файл заменён")
	}
	if got := readUpdateRecoveryTestFile(t, filepath.Join(result.Install, PortableUpdateExecutableName())); !bytes.Equal(got, nativeCLI) {
		t.Fatal("неверный бинарный файл в папке новой сборки")
	}
	if got := readUpdateRecoveryTestFile(t, filepath.Join(profile, "settings.json")); !bytes.Equal(got, settings) {
		t.Fatal("настройки живого профиля изменены")
	}

	checkProfile := func() {
		t.Helper()
		reopened, err := New(ctx, Options{DataDir: profile})
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		for _, id := range []string{epub.ID, txt.ID} {
			if _, err := reopened.OpenBook(ctx, id); err != nil {
				t.Fatalf("недоступна импортированная книга %s: %v", id, err)
			}
		}
		got, err := reopened.Catalog.GetAnnotation(ctx, note.ID)
		if err != nil || got.BookID != epub.ID || got.Text != note.Text || got.Position != note.Position {
			t.Fatalf("потеряны заметка или привязка: %+v %v", got, err)
		}
	}
	checkProfile()
	// Локаторы книг остаются абсолютными: восстанавливаем снимок на исходном пути.
	if err := os.Rename(profile, profile+"-after"); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(profile, os.DirFS(result.RecoveryProfile)); err != nil {
		t.Fatal(err)
	}
	checkProfile()
}

func portableUpdateEPUB(t *testing.T) []byte {
	t.Helper()
	var contents bytes.Buffer
	archive := zip.NewWriter(&contents)
	for _, entry := range [][2]string{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", "<container xmlns=\"urn:oasis:names:tc:opendocument:xmlns:container\"><rootfiles><rootfile full-path=\"package.opf\"/></rootfiles></container>"},
		{"package.opf", "<package xmlns=\"http://www.idpf.org/2007/opf\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\"><metadata><dc:title>Alder</dc:title><dc:language>en</dc:language></metadata><manifest><item id=\"ch\" href=\"chapter.xhtml\" media-type=\"application/xhtml+xml\"/></manifest><spine><itemref idref=\"ch\"/></spine></package>"},
		{"chapter.xhtml", "<html xmlns=\"http://www.w3.org/1999/xhtml\"><body><p>The alder is in bloom.</p></body></html>"},
	} {
		file, err := archive.CreateHeader(&zip.FileHeader{Name: entry[0], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(entry[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return contents.Bytes()
}

func buildPortableProbe(t *testing.T) []byte {
	t.Helper()
	directory := t.TempDir()
	source := filepath.Join(directory, "main.go")
	const stub = `package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("Foliowake 2.0.0")
		return
	}
	if len(os.Args) != 4 || os.Args[1] != "verify" || os.Args[2] != "--data" ||
		os.Getenv("FOLIOWAKE_TEST_WINDOWS_PORTABLE_PROBE_FAIL") != "" {
		os.Exit(1)
	}
	for _, name := range []string{"catalog.sqlite", "settings.json"} {
		if _, err := os.Stat(filepath.Join(os.Args[3], name)); err != nil {
			os.Exit(2)
		}
	}
}`
	if err := os.WriteFile(source, []byte(stub), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(directory, "probe.exe")
	command := exec.CommandContext(t.Context(), "go", "build", "-o", binary, source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("сборка тестового исполняемого файла: %v\n%s", err, output)
	}
	return readUpdateRecoveryTestFile(t, binary)
}
