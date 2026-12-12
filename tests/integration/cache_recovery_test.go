package integration

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnedProfileRemovesInterruptedReaderScratch(t *testing.T) {
	profile := t.TempDir()
	documents := filepath.Join(profile, "cache", "documents")
	if err := os.MkdirAll(documents, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".prepare-102", ".page-103", "published.fb2", ".unrelated"} {
		if err := os.WriteFile(filepath.Join(documents, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	newApp(t, profile)
	for _, name := range []string{".prepare-102", ".page-103"} {
		if _, err := os.Stat(filepath.Join(documents, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("временный файл %s остался после открытия: %v", name, err)
		}
	}
	for _, name := range []string{"published.fb2", ".unrelated"} {
		content, err := os.ReadFile(filepath.Join(documents, name))
		if err != nil || string(content) != name {
			t.Errorf("другой файл %s изменился: %q, %v", name, content, err)
		}
	}
}
