package tui

import (
	"context"
	"errors"
	"fmt"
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
		m.toast("Источник сохранён · s запускает индексацию", false)
		m.refreshSources()
	})
}

func (m *model) rebindSourceForm(current source.Definition) {
	if current.Kind != "files" && current.Kind != "inpx" {
		m.toast("Перепривязка доступна для локального источника", true)
		return
	}
	fields := []field{textField("path", "Новый локальный путь", current.Path, "Выберите перемещённую папку или файл того же источника")}
	if current.Kind == "inpx" {
		fields = append(fields, textField("archive_root", "Новая папка ZIP", "", "Пусто — сохранить прежнюю папку или искать ZIP рядом с перемещённым INPX"))
	}
	m.openForm("Перепривязка источника", fields, func(values map[string]string) error {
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
		details := sourcePreviewDetails(preview, oldPath)
		if !preview.CanSave {
			m.dialog = &dialog{kind: "help", title: "Источник требует проверки", help: details, parent: form}
			return
		}
		title := "Подключить источник?"
		if def.ID != "" {
			title = "Перепривязать источник?"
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
	status := "Книга добавлена в библиотеку"
	if imported.Duplicate {
		status = "Книга уже есть в библиотеке"
	}
	description := []rune(imported.Metadata.Description)
	if len(description) > 220 {
		description = append(description[:219], '…')
	}
	details := strings.Join([]string{status, strings.Join(imported.Metadata.Authors, ", "), string(description), imported.Warning}, "\n")
	m.choices(imported.Metadata.Title, details, []choice{
		{label: "Читать", action: func() { m.openBook(imported.ID, nil, "") }},
		{label: "Изменить сведения", action: func() { m.metadataForm(imported.Record) }},
	})
	m.refreshLibrary()
	m.refreshSources()
}

func sourcePreviewDetails(p service.SourcePreview, oldPath string) string {
	types := map[string]string{"directory": "папка", "file": "файл", "zip": "ZIP-архив", "inpx": "INPX", "opds": "OPDS"}
	lines := []string{"Тип: " + types[p.Type]}
	if p.Type == "opds" {
		lines = append(lines, "Адрес: "+p.Definition.URL)
	} else {
		if oldPath != "" {
			lines = append(lines, "Прежний путь: "+oldPath)
		}
		lines = append(lines, "Путь: "+p.Definition.Path, fmt.Sprintf("Записей в выборке: %d", p.Sampled))
		if p.Definition.ArchiveRoot != "" {
			lines = append(lines, "Папка ZIP: "+p.Definition.ArchiveRoot)
		}
		if p.Type == "inpx" || p.ArchivesPresent+p.ArchivesMissing > 0 {
			lines = append(lines, fmt.Sprintf("Архивов найдено: %d · недоступно: %d", p.ArchivesPresent, p.ArchivesMissing))
		}
		if oldPath != "" {
			lines = append(lines, fmt.Sprintf("Проверено: %d · Совпало: %d · Конфликты: %d", p.Checked, p.Matched, p.Conflicts))
		}
		if p.Limited {
			lines = append(lines, "Показана ограниченная выборка.")
		}
	}
	lines = append(lines, p.Warnings...)
	if len(p.INPXCandidates) > 1 {
		lines = append(lines, "Обнаружены файлы INPX:")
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
			m.toast("Источник перепривязан. Повторите сканирование клавишей s: "+result.ScanError, true)
		} else {
			m.toast("Источник перепривязан · F7 показывает задачу сканирования", false)
		}
		m.refreshSources()
		m.refreshJobs()
	})
}
