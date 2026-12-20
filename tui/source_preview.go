package tui

import (
	"context"
	"errors"
	"libreshelf/service"
	"libreshelf/source"
	"strings"
)

func (m *model) saveSourceForm(value source.Definition, form *dialog) {
	m.mutate(func(context.Context) (any, error) { return m.app.SaveSource(value) }, func(m *model, _ any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		if m.dialog == form {
			m.dialog = nil
		}
		m.toast(m.tr("Источник сохранён · s запускает индексацию", "Source saved · s starts indexing", "Дереккөз сақталды · s индекстеуді бастайды"), false)
		m.refreshSources()
	})
}

func (m *model) rebindSourceForm(current source.Definition) {
	if current.Kind != "files" && current.Kind != "inpx" {
		m.toast(m.tr("Перепривязка доступна для локального источника", "Relinking is available for a local source", "Қайта байланыстыру жергілікті дереккөз үшін қолжетімді"), true)
		return
	}
	fields := []field{textField("path", m.tr("Новый локальный путь", "New local path", "Жаңа жергілікті жол"), current.Path, m.tr("Выберите перемещённую папку или файл того же источника", "Choose the moved folder or file of the same source", "Сол дереккөздің жылжытылған қалтасын немесе файлын таңдаңыз"))}
	if current.Kind == "inpx" {
		fields = append(fields, textField("archive_root", m.tr("Новая папка ZIP", "New ZIP folder", "Жаңа ZIP қалтасы"), "", m.tr("Пусто — сохранить прежнюю папку или искать ZIP рядом с перемещённым INPX", "Leave blank to keep the previous folder or look for ZIP beside the moved INPX", "Бос қалса, бұрынғы қалта сақталады немесе ZIP жылжытылған INPX жанынан ізделеді")))
	}
	m.openForm(m.tr("Перепривязка источника", "Relink source", "Дереккөзді қайта байланыстыру"), fields, func(values map[string]string) error {
		path, archive := values["path"], values["archive_root"]
		if strings.TrimSpace(path) == "" && strings.TrimSpace(archive) == "" {
			return errors.New(m.tr("укажите новый путь источника или архивов", "enter the new source or archive path", "дереккөздің немесе архивтердің жаңа жолын көрсетіңіз"))
		}
		m.previewSourceChange(source.Definition{ID: current.ID, Path: path, ArchiveRoot: archive}, m.dialog, current.Path)
		return nil
	})
}

func (m *model) previewSourceChange(def source.Definition, form *dialog, oldPath string) {
	m.mutate(func(ctx context.Context) (any, error) {
		if def.ID == "" && def.URL == "" && (def.Kind == "auto" || def.Kind == "files") {
			if imported, recognized, err := m.app.ImportBookPath(ctx, def.Path); recognized {
				return imported, err
			}
		}
		return m.app.PreviewSource(ctx, def)
	}, func(m *model, value any, err error) {
		if m.dialog != form {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		if imported, ok := value.(service.ImportedBook); ok {
			m.dialog = nil
			m.previewImportedBook(imported)
			return
		}
		preview := value.(service.SourcePreview)
		details := m.sourcePreviewDetails(preview, oldPath)
		if !preview.CanSave {
			m.dialog = &dialog{kind: "help", title: m.tr("Источник требует проверки", "Source needs review", "Дереккөзді тексеру қажет"), help: details, parent: form}
			return
		}
		title := m.tr("Подключить источник?", "Connect source?", "Дереккөзді қосу керек пе?")
		if def.ID != "" {
			title = m.tr("Перепривязать источник?", "Relink source?", "Дереккөзді қайта байланыстыру керек пе?")
		}
		m.confirm(title, details, func() {
			m.dialog = form
			if def.ID == "" {
				m.saveSourceForm(preview.Definition, form)
			} else {
				m.applySourceRebind(preview.Definition, form)
			}
		})
	})
}

func (m *model) previewImportedBook(imported service.ImportedBook) {
	status := m.tr("Книга добавлена в библиотеку", "Book added to library", "Кітап кітапханаға қосылды")
	if imported.Duplicate {
		status = m.tr("Книга уже есть в библиотеке", "Book is already in the library", "Кітап кітапханада бар")
	}
	description := []rune(imported.Metadata.Description)
	if len(description) > 220 {
		description = append(description[:219], '…')
	}
	details := strings.Join([]string{status, strings.Join(imported.Metadata.Authors, ", "), string(description), imported.Warning}, "\n")
	m.choices(imported.Metadata.Title, details, []choice{
		{label: m.tr("Читать", "Read", "Оқу"), action: func() { m.openBook(imported.ID, nil, "") }},
		{label: m.tr("Изменить сведения", "Edit metadata", "Метадеректерді өзгерту"), action: func() { m.metadataForm(imported.Record) }},
	})
	m.refreshLibrary()
	m.refreshSources()
}

func (m *model) sourcePreviewDetails(p service.SourcePreview, oldPath string) string {
	types := map[string]string{"directory": m.tr("папка", "folder", "қалта"), "file": m.tr("файл", "file", "файл"), "zip": m.tr("ZIP-архив", "ZIP archive", "ZIP архиві"), "inpx": "INPX", "opds": "OPDS"}
	lines := []string{m.tr("Тип: ", "Type: ", "Түрі: ") + types[p.Type]}
	if p.Type == "opds" {
		lines = append(lines, m.tr("Адрес: ", "Address: ", "Мекенжай: ")+p.Definition.URL)
	} else {
		if oldPath != "" {
			lines = append(lines, m.tr("Прежний путь: ", "Previous path: ", "Бұрынғы жол: ")+oldPath)
		}
		lines = append(lines, m.tr("Путь: ", "Path: ", "Жол: ")+p.Definition.Path, m.formatNumbers(m.tr("Записей в выборке: %d", "Sampled records: %d", "Іріктемедегі жазбалар: %d"), p.Sampled))
		if p.Definition.ArchiveRoot != "" {
			lines = append(lines, m.tr("Папка ZIP: ", "ZIP folder: ", "ZIP қалтасы: ")+p.Definition.ArchiveRoot)
		}
		if p.Type == "inpx" || p.ArchivesPresent+p.ArchivesMissing > 0 {
			lines = append(lines, m.formatNumbers(m.tr("Архивов найдено: %d · недоступно: %d", "Archives found: %d · unavailable: %d", "Табылған архивтер: %d · қолжетімсіз: %d"), p.ArchivesPresent, p.ArchivesMissing))
		}
		if oldPath != "" {
			lines = append(lines, m.formatNumbers(m.tr("Проверено: %d · Совпало: %d · Конфликты: %d", "Checked: %d · Matched: %d · Conflicts: %d", "Тексерілгені: %d · Сәйкес: %d · Қақтығыстар: %d"), p.Checked, p.Matched, p.Conflicts))
		}
		if p.Limited {
			lines = append(lines, m.tr("Показана ограниченная выборка.", "A limited sample is shown.", "Шектеулі іріктеме көрсетілді."))
		}
	}
	lines = append(lines, p.Warnings...)
	if len(p.INPXCandidates) > 1 {
		lines = append(lines, m.tr("Обнаружены файлы INPX:", "INPX files found:", "INPX файлдары табылды:"))
		lines = append(lines, p.INPXCandidates...)
	}
	return strings.Join(lines, "\n")
}

func (m *model) applySourceRebind(def source.Definition, form *dialog) {
	m.mutate(func(ctx context.Context) (any, error) {
		return m.app.RebindSource(ctx, def.ID, def.Path, def.ArchiveRoot)
	}, func(m *model, value any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		if m.dialog == form {
			m.dialog = nil
		}
		result := value.(service.SourceRebindResult)
		if result.ScanError != "" {
			m.toast(m.tr("Источник перепривязан. Повторите сканирование клавишей s: ", "Source relinked. Press s to retry scanning: ", "Дереккөз қайта байланыстырылды. Сканерлеуді қайталау үшін s пернесін басыңыз: ")+result.ScanError, true)
		} else {
			m.toast(m.tr("Источник перепривязан · F7 показывает задачу сканирования", "Source relinked · F7 shows the scanning task", "Дереккөз қайта байланыстырылды · F7 сканерлеу тапсырмасын көрсетеді"), false)
		}
		m.refreshSources()
		m.refreshJobs()
	})
}
