package tui

import (
	"libreshelf/jobs"
	"strings"
)

func (m *model) jobTitle(job jobs.Snapshot) string {
	prefix, suffix, hasSuffix := strings.Cut(job.Title, " · ")
	switch {
	case job.Kind == "metadata" && prefix == "Метаданные":
		prefix = m.tr(prefix, "Metadata", "Метадеректер")
	case job.Kind == "demo" && prefix == "Создание первой полки":
		prefix = m.tr(prefix, "Creating the first shelf", "Бірінші сөрені жасау")
	case job.Kind == "text-index" && prefix == "Полнотекстовая индексация":
		prefix = m.tr(prefix, "Full-text indexing", "Толық мәтінді индекстеу")
	case job.Kind == "enrich" && prefix == "Встроенные сведения":
		prefix = m.tr(prefix, "Embedded metadata", "Кірістірілген метадеректер")
	case job.Kind == "enrich" && prefix == "Обложка и описание":
		prefix = m.tr(prefix, "Cover and description", "Мұқаба және сипаттама")
	case job.Kind == "enrich" && prefix == "Извлечение обложек и описаний":
		prefix = m.tr(prefix, "Extracting covers and descriptions", "Мұқабалар мен сипаттамаларды шығару")
	case job.Kind == "scan" && prefix == "Обновление серий":
		prefix = m.tr(prefix, "Updating series", "Серияларды жаңарту")
	case job.Kind == "scan" && prefix == "Индексация":
		prefix = m.tr(prefix, "Indexing", "Индекстеу")
	case job.Kind == "pdf-ocr" && prefix == "Распознавание PDF":
		prefix = m.tr(prefix, "PDF recognition", "PDF-ті тану")
	default:
		return job.Title
	}
	if hasSuffix {
		return prefix + " · " + suffix
	}
	return prefix
}

func (m *model) jobPhase(phase string) string {
	switch phase {
	case "catalog":
		return m.tr("Каталог", "Catalog", "Каталог")
	case "comics":
		return m.tr("Комиксы", "Comics", "Комикстер")
	case "files":
		return m.tr("Файлы", "Files", "Файлдар")
	case "inpx":
		return "INPX"
	case "metadata":
		return m.tr("Метаданные", "Metadata", "Метадеректер")
	case "pdf-ocr":
		return m.tr("Распознавание PDF", "PDF recognition", "PDF-ті тану")
	case "pdf-ocr-no-text":
		return m.tr("Текст PDF не найден", "No PDF text found", "PDF мәтіні табылмады")
	case "presence":
		return m.tr("Проверка наличия файлов", "Checking file availability", "Файлдардың бар-жоғын тексеру")
	case "text-index":
		return m.tr("Индексация текста", "Text indexing", "Мәтінді индекстеу")
	case "runtime":
		return m.tr("Подготовка среды", "Preparing runtime", "Орта дайындау")
	case "verify":
		return m.tr("Проверка", "Verification", "Тексеру")
	case "space":
		return m.tr("Проверка места", "Checking disk space", "Диск орнын тексеру")
	case "download":
		return m.tr("Загрузка", "Downloading", "Жүктеп алу")
	case "completed", "done":
		return m.tr("Готово", "Completed", "Дайын")
	default:
		return phase
	}
}
