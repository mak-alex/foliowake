package bookimportandroid

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanupKeepsOriginalFiles(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "libreshelf-book-import-selection")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	copy := filepath.Join(stage, "0-Книга.EPUB")
	original := filepath.Join(root, "Книга.EPUB")
	for _, path := range []string{copy, original} {
		if err := os.WriteFile(path, []byte("epub"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	selection := Selection{Files: []File{{Path: copy}, {Path: original}}, stage: stage}
	selection.Cleanup()
	selection.Cleanup()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatalf("временные файлы не удалены: %v", err)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatalf("исходная книга затронута: %v", err)
	}
}
