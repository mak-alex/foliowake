package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/config"
	"libreshelf/instance"
	"libreshelf/service"
	"libreshelf/source"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestPersonalBackupRestoresAnIndependentProfile(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	original := []byte("Резервная копия\n\nТекст хранится в исходном файле.")
	path := filepath.Join(root, "Оригинал.txt")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "active"))
	scanSource(t, app, source.Definition{ID: "books", Kind: "files", Path: path, Enabled: true})
	page, err := app.Catalog.Search(ctx, catalog.Query{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("книги: %+v, %v", page, err)
	}
	record := page.Items[0]
	position := book.Position{ContentID: "sha256:fixture", Block: 1, Offset: 3, Fraction: .4}
	status := "planned"
	favorite := true
	if _, err := app.Catalog.PatchState(ctx, record.ID, catalog.StatePatch{Position: &position, Status: &status, Favorite: &favorite}); err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, record.ID, catalog.Annotation{Kind: "note", Text: "Заметка для проверки", Position: position, Tags: []string{"Чтение", "Архив"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Catalog.AddAnnotation(ctx, record.ID, catalog.Annotation{Kind: "bookmark", Position: position}); err != nil {
		t.Fatal(err)
	}
	collection, err := app.Catalog.SaveCollection(ctx, catalog.Collection{ID: "old-custom-id", Name: "Проверочная полка"})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.AddToCollection(ctx, collection.ID, []string{record.ID}); err != nil {
		t.Fatal(err)
	}
	smart, err := app.Catalog.SaveCollection(ctx, catalog.Collection{Name: "Умная полка", Query: "favorite=true"})
	if err != nil {
		t.Fatal(err)
	}
	record.Metadata.Title = "Ручное название"
	if err := app.Catalog.SetMetadata(ctx, record.ID, record.Metadata, true); err != nil {
		t.Fatal(err)
	}
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	coverPath := filepath.Join(app.DataDir, "overrides", "covers", record.ID+".cover")
	if err := os.MkdirAll(filepath.Dir(coverPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverPath, cover.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.SetCoverSource(ctx, record.ID, coverPath, "image/png", "manual"); err != nil {
		t.Fatal(err)
	}
	settings := app.Config()
	settings.Library.GenreMapping["fixture"] = "Проверочный жанр"
	settings.Server.AllowRemote = true
	settings.Server.Token = "private-test-token-not-for-backup"
	settings.PDF.TextCommand = "private-test-custom-executable"
	if err := app.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}

	var backup bytes.Buffer
	summary, err := app.WriteBackup(ctx, &backup)
	if err != nil || summary.Books != 1 || summary.Annotations != 2 || summary.Collections != 2 || summary.Covers != 1 {
		t.Fatalf("состав копии: %+v, %v", summary, err)
	}
	for _, private := range []string{settings.Server.Token, settings.PDF.TextCommand, string(original)} {
		if bytes.Contains(backup.Bytes(), []byte(private)) {
			t.Fatalf("приватные данные вошли в копию: %q", private)
		}
	}
	preview, err := service.InspectBackup(ctx, bytes.NewReader(backup.Bytes()))
	if err != nil || preview != summary {
		t.Fatalf("предпросмотр: %+v, %v", preview, err)
	}
	tampered := bytes.Replace(backup.Bytes(), []byte("Заметка для проверки"), []byte("Подмена для проверки"), 1)
	target := filepath.Join(root, "restored")
	if _, err = service.RestoreBackup(ctx, bytes.NewReader(tampered), target); err == nil {
		t.Fatal("копия с изменённой контрольной суммой принята")
	}
	if _, err = os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("после отказа появился профиль: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = service.RestoreBackup(cancelled, bytes.NewReader(backup.Bytes()), target); !errors.Is(err, context.Canceled) {
		t.Fatalf("отмена восстановления: %v", err)
	}
	if _, err = os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("после отмены появился профиль: %v", err)
	}
	if _, err = service.RestoreBackup(ctx, bytes.NewReader(backup.Bytes()), app.DataDir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("существующий профиль должен сохраниться: %v", err)
	}
	if _, err = service.RestoreBackup(ctx, bytes.NewReader(backup.Bytes()), target); err != nil {
		t.Fatal(err)
	}
	restored := newApp(t, target)
	shelves, err := restored.Catalog.Collections(ctx)
	if err != nil || len(shelves) != 2 || (shelves[0].ID != smart.ID && shelves[1].ID != smart.ID) {
		t.Fatalf("восстановленные коллекции: %+v, %v", shelves, err)
	}
	page, err = restored.Catalog.Search(ctx, catalog.Query{CollectionID: collection.ID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("восстановленная полка: %+v, %v", page, err)
	}
	got := page.Items[0]
	if got.ID != record.ID || got.Metadata.Title != record.Metadata.Title || got.MetadataState != "manual" ||
		got.State.Position != position || !got.State.Favorite || got.State.Status != status {
		t.Fatalf("восстановленная запись: %+v", got)
	}
	gotNote, err := restored.Catalog.GetAnnotation(ctx, note.ID)
	if err != nil || gotNote.Text != note.Text || gotNote.Position != note.Position || !slices.Equal(gotNote.Tags, note.Tags) {
		t.Fatalf("восстановленная заметка: %+v, %v", gotNote, err)
	}
	gotCover, mime, err := restored.Cover(ctx, record.ID)
	if err != nil || mime != "image/png" || !bytes.Equal(gotCover, cover.Bytes()) {
		t.Fatalf("восстановленная обложка: %s, %v", mime, err)
	}
	gotConfig := restored.Config()
	if gotConfig.Library.GenreMapping["fixture"] != settings.Library.GenreMapping["fixture"] ||
		gotConfig.Server.AllowRemote || gotConfig.Server.Token != "" || gotConfig.PDF.TextCommand != config.Default().PDF.TextCommand {
		t.Fatal("параметры восстановлены с нарушением правил переноса")
	}
	gotOriginal, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(gotOriginal, original) {
		t.Fatalf("изменён исходный файл: %v", err)
	}
	if err := restored.Catalog.Integrity(ctx); err != nil {
		t.Fatal(err)
	}
	concurrent := filepath.Join(root, "concurrent")
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := service.RestoreBackup(ctx, bytes.NewReader(backup.Bytes()), concurrent)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, os.ErrExist)) || (second == nil && errors.Is(first, os.ErrExist))) {
		t.Fatalf("конкурентное восстановление: %v и %v", first, second)
	}
}

func TestLegacyBackupPreservesExplicitReaderTheme(t *testing.T) {
	settings := config.Default()
	settings.Reader.Theme = "dark"
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	legacy := bytes.Replace(raw, []byte(`"alignment":"left",`), nil, 1)
	legacy = bytes.Replace(legacy, []byte(`"full_width":false,`), nil, 1)
	payload := fmt.Sprintf(`{"settings":%s,"catalog":{},"covers":[]}`, legacy)
	backup := fmt.Sprintf(`{"version":1,"sha256":"%x","payload":%s}`, sha256.Sum256([]byte(payload)), payload)
	target := filepath.Join(t.TempDir(), "restored")
	if _, err := service.RestoreBackup(t.Context(), bytes.NewBufferString(backup), target); err != nil {
		t.Fatal(err)
	}
	store, err := config.Open(filepath.Join(target, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	reader := store.Snapshot().Reader
	if reader.Theme != "dark" || reader.Alignment != "left" || reader.FullWidth {
		t.Fatalf("параметры чтения из прежней копии: %+v", reader)
	}
}

func TestBackupConflictModesPreserveClosedProfile(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("атомарный обмен каталогами проверяется на целевых платформах")
	}
	ctx := t.Context()
	root := t.TempDir()
	original := []byte("Источник вне профиля\n\nЛичные данные хранятся отдельно.")
	path := filepath.Join(root, "book.txt")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	app := newApp(t, filepath.Join(root, "source"))
	scanSource(t, app, source.Definition{ID: "source", Kind: "files", Path: path, Enabled: true})
	page, err := app.Catalog.Search(ctx, catalog.Query{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("книги: %+v, %v", page, err)
	}
	r := page.Items[0]
	old := book.Position{ContentID: "sha256:fixture", Offset: 1, Fraction: .2}
	if _, err = app.Catalog.PatchState(ctx, r.ID, catalog.StatePatch{Position: &old}); err != nil {
		t.Fatal(err)
	}
	note, err := app.Catalog.AddAnnotation(ctx, r.ID, catalog.Annotation{Kind: "note", Text: "Текст в копии", Position: old})
	if err != nil {
		t.Fatal(err)
	}
	r.Metadata.Title = "Название в копии"
	if err := app.Catalog.SetMetadata(ctx, r.ID, r.Metadata, true); err != nil {
		t.Fatal(err)
	}
	var inputCover bytes.Buffer
	if err := png.Encode(&inputCover, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	coverPath := filepath.Join(app.DataDir, "overrides", "covers", r.ID+".cover")
	if err := os.MkdirAll(filepath.Dir(coverPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverPath, inputCover.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.Catalog.SetCoverSource(ctx, r.ID, coverPath, "image/png", "manual"); err != nil {
		t.Fatal(err)
	}
	var backup bytes.Buffer
	if _, err := app.WriteBackup(ctx, &backup); err != nil {
		t.Fatal(err)
	}
	read := func() *bytes.Reader { return bytes.NewReader(backup.Bytes()) }
	target := filepath.Join(root, "target")
	if _, err = service.RestoreBackup(ctx, read(), target); err != nil {
		t.Fatal(err)
	}
	profile := newApp(t, target)
	current := old
	current.Offset = 6
	current.Fraction = .9
	if _, err = profile.Catalog.PatchState(ctx, r.ID, catalog.StatePatch{Position: &current}); err != nil {
		t.Fatal(err)
	}
	note.Text = "Текущий текст"
	if _, err = profile.Catalog.UpdateAnnotation(ctx, note.ID, note); err != nil {
		t.Fatal(err)
	}
	r.Metadata.Title = "Текущее ручное название"
	if err = profile.Catalog.SetMetadata(ctx, r.ID, r.Metadata, true); err != nil {
		t.Fatal(err)
	}
	legacyCover := filepath.Join(target, "overrides", "covers", r.ID+".cover")
	historical := []byte("Прежние байты обложки")
	if err := os.WriteFile(legacyCover, historical, 0600); err != nil {
		t.Fatal(err)
	}
	if err := profile.Catalog.SetCoverSource(ctx, r.ID, "", "", ""); err != nil {
		t.Fatal(err)
	}
	settings := profile.Config()
	settings.Appearance.Theme = "sepia"
	if err := profile.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(target, "local-original.txt")
	if err := os.WriteFile(inside, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = service.RestoreBackupToProfile(ctx, read(), target, service.RestoreReplace); !errors.Is(err, instance.ErrInUse) {
		t.Fatalf("открытый профиль был доступен для замены: %v", err)
	}
	if err := profile.Close(); err != nil {
		t.Fatal(err)
	}
	legacy, err := sql.Open("sqlite", filepath.Join(target, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(ctx, `ALTER TABLE annotations DROP COLUMN tags`)
	if err = errors.Join(err, legacy.Close()); err != nil {
		t.Fatal(err)
	}
	preview, err := service.PreviewBackup(ctx, read(), target)
	if err != nil || !preview.TargetExists || preview.Conflicts.ReadingStates != 1 ||
		preview.Conflicts.Annotations != 1 || preview.Conflicts.ManualMetadata != 1 || !preview.Conflicts.Settings {
		t.Fatalf("конфликты не обнаружены: %+v, %v", preview, err)
	}
	originalDB, err := os.ReadFile(filepath.Join(target, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.RestoreBackupToProfile(ctx, bytes.NewBufferString("{}"), target, service.RestoreReplace); err == nil {
		t.Fatal("повреждённая копия заменила профиль")
	}
	afterFailure, err := os.ReadFile(filepath.Join(target, "catalog.sqlite"))
	if err != nil || !bytes.Equal(afterFailure, originalDB) {
		t.Fatalf("каталог изменился после отказа: %v", err)
	}
	pipe := filepath.Join(target, "profile-test-pipe")
	if output, err := exec.CommandContext(ctx, "mkfifo", pipe).CombinedOutput(); err != nil {
		t.Fatalf("создание контрольного канала: %v, %s", err, output)
	}
	if _, err = service.RestoreBackupToProfile(ctx, read(), target, service.RestoreReplace); err == nil {
		t.Fatal("неподдерживаемый файл профиля не остановил подготовку")
	}
	afterFailure, err = os.ReadFile(filepath.Join(target, "catalog.sqlite"))
	if err != nil || !bytes.Equal(afterFailure, originalDB) {
		t.Fatalf("каталог изменился после неудачной подготовки: %v", err)
	}
	if err := os.Remove(pipe); err != nil {
		t.Fatal(err)
	}
	merged, err := service.RestoreBackupToProfile(ctx, read(), target, service.RestoreMerge)
	if err != nil || merged.PreviousProfile == "" {
		t.Fatalf("слияние: %+v, %v", merged, err)
	}
	profile = newApp(t, target)
	got, err := profile.Catalog.Get(ctx, r.ID)
	if err != nil || got.State.Position != current || got.Metadata.Title != r.Metadata.Title || profile.Config().Appearance.Theme != "sepia" {
		t.Fatalf("слияние потеряло текущие данные: %+v, %v", got, err)
	}
	historicalBytes, err := os.ReadFile(legacyCover)
	if err != nil || !bytes.Equal(historicalBytes, historical) {
		t.Fatalf("слияние изменило файл прежней обложки: %v", err)
	}
	mergedCover, mime, err := profile.Cover(ctx, r.ID)
	if err != nil || mime != "image/png" || !bytes.Equal(mergedCover, inputCover.Bytes()) {
		t.Fatalf("обложка из копии недоступна: %s, %v", mime, err)
	}
	gotNote, err := profile.Catalog.GetAnnotation(ctx, note.ID)
	if err != nil || gotNote.Text != note.Text {
		t.Fatalf("слияние потеряло текущую заметку: %+v, %v", gotNote, err)
	}
	if err := profile.Close(); err != nil {
		t.Fatal(err)
	}
	replaced, err := service.RestoreBackupToProfile(ctx, read(), target, service.RestoreReplace)
	if err != nil || replaced.PreviousProfile == "" {
		t.Fatalf("замена: %+v, %v", replaced, err)
	}
	profile = newApp(t, target)
	got, err = profile.Catalog.Get(ctx, r.ID)
	if err != nil || got.State.Position != old || got.Metadata.Title != "Название в копии" || profile.Config().Appearance.Theme == "sepia" {
		t.Fatalf("замена не применила резервную копию: %+v, %v", got, err)
	}
	rollback := newApp(t, replaced.PreviousProfile)
	got, err = rollback.Catalog.Get(ctx, r.ID)
	if err != nil || got.State.Position != current || got.Metadata.Title != r.Metadata.Title {
		t.Fatalf("предыдущий профиль повреждён: %+v, %v", got, err)
	}
	for _, originalPath := range []string{path, inside} {
		data, err := os.ReadFile(originalPath)
		if err != nil || !bytes.Equal(data, original) {
			t.Fatalf("изменился исходный файл: %v", err)
		}
	}
}
