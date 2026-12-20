package jobs

import "strings"

// TitleLabels translates generated prefixes only. Titles supplied by a user stay intact.
func TitleLabels(job Snapshot) (ru, en, kk string) {
	prefix, suffix, hasSuffix := strings.Cut(job.Title, " · ")
	switch {
	case job.Kind == "metadata" && prefix == "Метаданные":
		en, kk = "Metadata", "Метадеректер"
	case job.Kind == "demo" && prefix == "Создание первой полки":
		en, kk = "Creating the first shelf", "Бірінші сөрені жасау"
	case job.Kind == "text-index" && prefix == "Полнотекстовая индексация":
		en, kk = "Full-text indexing", "Толық мәтінді индекстеу"
	case job.Kind == "enrich" && prefix == "Встроенные сведения":
		en, kk = "Embedded metadata", "Кірістірілген метадеректер"
	case job.Kind == "enrich" && prefix == "Обложка и описание":
		en, kk = "Cover and description", "Мұқаба және сипаттама"
	case job.Kind == "enrich" && prefix == "Извлечение обложек и описаний":
		en, kk = "Extracting covers and descriptions", "Мұқабалар мен сипаттамаларды шығару"
	case job.Kind == "scan" && prefix == "Обновление серий":
		en, kk = "Updating series", "Серияларды жаңарту"
	case job.Kind == "scan" && prefix == "Индексация":
		en, kk = "Indexing", "Индекстеу"
	case job.Kind == "pdf-ocr" && prefix == "Распознавание PDF":
		en, kk = "PDF recognition", "PDF-ті тану"
	default:
		return job.Title, job.Title, job.Title
	}
	if hasSuffix {
		en += " · " + suffix
		kk += " · " + suffix
	}
	return job.Title, en, kk
}

func PhaseLabels(phase string) (ru, en, kk string) {
	switch phase {
	case "catalog":
		return "Каталог", "Catalog", "Каталог"
	case "comics":
		return "Комиксы", "Comics", "Комикстер"
	case "files":
		return "Файлы", "Files", "Файлдар"
	case "inpx":
		return "INPX", "INPX", "INPX"
	case "metadata":
		return "Метаданные", "Metadata", "Метадеректер"
	case "pdf-ocr":
		return "Распознавание PDF", "PDF recognition", "PDF-ті тану"
	case "pdf-ocr-no-text":
		return "Текст PDF не найден", "No PDF text found", "PDF мәтіні табылмады"
	case "presence":
		return "Проверка наличия файлов", "Checking file availability", "Файлдардың бар-жоғын тексеру"
	case "text-index":
		return "Индексация текста", "Text indexing", "Мәтінді индекстеу"
	case "runtime":
		return "Подготовка среды", "Preparing runtime", "Орта дайындау"
	case "verify":
		return "Проверка", "Verification", "Тексеру"
	case "space":
		return "Проверка места", "Checking disk space", "Диск орнын тексеру"
	case "download":
		return "Загрузка", "Downloading", "Жүктеп алу"
	case "completed", "done":
		return "Готово", "Completed", "Дайын"
	default:
		return phase, phase, phase
	}
}
