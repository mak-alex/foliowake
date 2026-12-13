package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"libreshelf/format/audio"
	"libreshelf/source"
)

func TestAudiobookFolderFitsManagedZIP(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	fixture, err := os.ReadFile("../tests/testdata/audiobook-sine.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01.mp3"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const maxFile = 128 << 20
	plan, err := audio.PlanFolder(ctx, root, "Сборник", "", maxFile)
	if err != nil {
		t.Fatal(err)
	}
	album, err := os.Create(filepath.Join(dir, "packed.audiobook"))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(audio.WriteFolder(ctx, root, plan, album, maxFile), album.Close()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.Stat(album.Name())
	if err != nil {
		t.Fatal(err)
	}
	member := managedMemberName("", plan.Title, strings.Repeat("0", 24), "audiobook")
	staged, err := stageArchive(ctx, dir, nil, album.Name(), member, raw.Size(), managedZIPLimit)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := os.Stat(staged)
	if err != nil {
		t.Fatal(err)
	}
	if packed.Size() >= raw.Size() {
		t.Fatal("тестовый сборник должен сжиматься во внешнем ZIP")
	}
	if err := checkAudiobookFolderSize(ctx, root, plan, maxFile, packed.Size()); !errors.Is(err, source.ErrLimitExceeded) {
		t.Fatalf("ZIP ровно на границе должен отклоняться: %v", err)
	}
	if err := checkAudiobookFolderSize(ctx, root, plan, maxFile, packed.Size()+1); err != nil {
		t.Fatalf("сжатый сборник меньше границы: %v", err)
	}
}
