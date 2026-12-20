package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/egoist/mygo"
	"libreshelf/format"
	"libreshelf/source"
)

func (r localImportReport) counts(language androidLanguage) string {
	return fmt.Sprintf(language.tr(
		"Добавлено: %d\nУже в библиотеке: %d\nПропущено: %d",
		"Added: %d\nAlready in the library: %d\nSkipped: %d",
		"Қосылды: %d\nКітапханада бар: %d\nӨткізілді: %d",
	), r.added, r.duplicates, r.skipped)
}

func (language androidLanguage) importError(err error) string {
	tr := language.tr
	if native, ok := errors.AsType[*mygo.NativeError](err); ok {
		switch native.Code {
		case "Busy":
			return tr("Сначала завершите текущий импорт книг.", "Finish the current import first.", "Алдымен ағымдағы импорттауды аяқтаңыз.")
		case "Unavailable":
			return tr("Откройте Foliowake, чтобы выбрать книги.", "Open Foliowake to select books.", "Кітап таңдау үшін Foliowake қолданбасын ашыңыз.")
		case "PermissionDenied":
			return tr("Разрешите доступ ко всем файлам в настройках Android или выберите отдельную папку.", "Allow access to all files in Android settings or choose a folder.", "Android баптауларында барлық файлға кіруге рұқсат беріңіз немесе жеке қалтаны таңдаңыз.")
		case "Settings":
			return tr("Откройте настройки Foliowake в Android или выберите отдельную папку.", "Open Foliowake's Android settings or choose a folder.", "Foliowake қолданбасының Android баптауларын ашыңыз немесе жеке қалтаны таңдаңыз.")
		case "Cancelled":
			return tr("Импорт остановлен.", "Import stopped.", "Импорттау тоқтатылды.")
		case "Request":
			return tr("Не удалось подготовить импорт. Попробуйте снова.", "Could not prepare the import. Try again.", "Импорттауды дайындау мүмкін болмады. Қайта көріңіз.")
		case "NoMethod":
			return tr("Неизвестный запрос импорта. Обновите приложение.", "Unknown import request. Update the app.", "Белгісіз импорттау сұрауы. Қолданбаны жаңартыңыз.")
		case "Picker":
			return tr("Не удалось открыть выбор книг. Попробуйте снова.", "Could not open the book picker. Try again.", "Кітап таңдау терезесін ашу мүмкін болмады. Қайта көріңіз.")
		case "Read":
			return tr("Не удалось прочитать выбранные файлы. Проверьте доступ и свободное место.", "Could not read the selected files. Check access and free space.", "Таңдалған файлдарды оқу мүмкін болмады. Рұқсаттар мен бос орынды тексеріңіз.")
		}
	}
	switch {
	case errors.Is(err, context.Canceled):
		return tr("Импорт остановлен.", "Import stopped.", "Импорттау тоқтатылды.")
	case errors.Is(err, fs.ErrPermission):
		return tr("Не удалось открыть файл. Проверьте права доступа.", "The file could not be accessed. Check its permissions.", "Файлға кіру мүмкін болмады. Рұқсаттарды тексеріңіз.")
	case errors.Is(err, fs.ErrNotExist):
		return tr("Не удалось найти выбранный файл.", "The selected file could not be found.", "Таңдалған файл табылмады.")
	case errors.Is(err, format.ErrMalformed), errors.Is(err, zip.ErrFormat), errors.Is(err, zip.ErrChecksum):
		return tr("Книга или архив повреждены.", "The book or archive is damaged.", "Кітап немесе мұрағат бүлінген.")
	case errors.Is(err, format.ErrUnsupported):
		return tr(err.Error(), "This book format is not supported.", "Кітаптың бұл пішіміне қолдау көрсетілмейді.")
	case errors.Is(err, format.ErrLimit), errors.Is(err, source.ErrLimitExceeded):
		return tr("Превышено ограничение размера книги или архива.", "The book or archive exceeds the import limit.", "Кітап немесе мұрағат импорттау шегінен асады.")
	default:
		return tr(err.Error(), "Could not read the selected files. Check access and free space.", "Таңдалған файлдарды оқу мүмкін болмады. Рұқсаттар мен бос орынды тексеріңіз.")
	}
}
