package main

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/egoist/mygo"
	"libreshelf/format"
)

func TestAndroidImportCountsUsePreferredLanguage(t *testing.T) {
	report := localImportReport{added: 1, duplicates: 2, skipped: 3}
	for _, test := range []struct {
		tag, want string
	}{
		{"en-US", "Added: 1\nAlready in the library: 2\nSkipped: 3"},
		{"ru-RU", "Добавлено: 1\nУже в библиотеке: 2\nПропущено: 3"},
		{"kk-KZ", "Қосылды: 1\nКітапханада бар: 2\nӨткізілді: 3"},
	} {
		t.Run(test.tag, func(t *testing.T) {
			language := androidScreenLanguage([]string{test.tag})
			if got := report.counts(language); got != test.want {
				t.Fatalf("сводка импорта: %q, ожидали %q", got, test.want)
			}
		})
	}
}

func TestAndroidImportErrorLocalizesWrappedCauses(t *testing.T) {
	permission := &mygo.NativeError{Code: "PermissionDenied", Message: "отказано"}
	corrupt := fmt.Errorf("не удалось прочитать книгу: %w", format.ErrMalformed)
	unknown := errors.New("внутренняя ошибка")
	for _, test := range []struct {
		language androidLanguage
		err      error
		want     string
	}{
		{"en", fmt.Errorf("плагин: %w", permission), "Allow access to all files in Android settings or choose a folder."},
		{"kk", permission, "Android баптауларында барлық файлға кіруге рұқсат беріңіз немесе жеке қалтаны таңдаңыз."},
		{"ru", permission, "Разрешите доступ ко всем файлам в настройках Android или выберите отдельную папку."},
		{"en", corrupt, "The book or archive is damaged."},
		{"kk", corrupt, "Кітап немесе мұрағат бүлінген."},
		{"ru", corrupt, "Книга или архив повреждены."},
		{"kk", &fs.PathError{Op: "open", Path: "/fixture.epub", Err: fs.ErrPermission}, "Файлға кіру мүмкін болмады. Рұқсаттарды тексеріңіз."},
		{"en", unknown, "Could not read the selected files. Check access and free space."},
	} {
		if got := test.language.importError(test.err); got != test.want {
			t.Errorf("%s: %v: получили %q, ожидали %q", test.language, test.err, got, test.want)
		}
	}
}
