package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"libreshelf/service"
	"os"
	"strings"
)

func (m *model) backupMenu() {
	m.choices("Резервная копия и восстановление", "↑/↓ — выбрать · Enter — открыть", []choice{
		{label: "Создать резервную копию", action: m.backupForm},
		{label: "Восстановить отдельный профиль", action: func() { m.restoreForm("") }},
		{label: "Объединить с закрытым профилем", action: func() { m.restoreForm(service.RestoreMerge) }},
		{label: "Заменить данные закрытого профиля", action: func() { m.restoreForm(service.RestoreReplace) }},
	})
}

func (m *model) backupForm() {
	m.openForm("Новый файл резервной копии", []field{
		textField("path", "Путь к файлу копии", "", "Копия содержит личные данные и настройки"),
	}, func(values map[string]string) error {
		path := values["path"]
		if strings.TrimSpace(path) == "" {
			return errors.New(m.tr("укажите новый файл резервной копии", "enter a new backup filename", "жаңа сақтық көшірме файлын көрсетіңіз"))
		}
		form := m.dialog
		m.mutate(func(ctx context.Context) (any, error) {
			return m.app.BackupToFile(ctx, path)
		}, func(m *model, value any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			if m.dialog == form {
				m.dialog = nil
			}
			m.toast("Резервная копия сохранена · "+backupCounts(value.(service.BackupSummary)), false)
		})
		return nil
	})
}

type backupPreview struct {
	details service.RestorePreview
	digest  []byte
}

func (m *model) restoreForm(mode service.RestoreMode) {
	title, confirmation := "Восстановление отдельного профиля", "Восстановить отдельный профиль?"
	targetLabel, targetHelp := "Новый каталог профиля", "Родительский каталог должен существовать"
	var consequence string
	if mode != "" {
		targetLabel, targetHelp = "Каталог закрытого профиля", "Завершите работу LibreShelf с этим профилем"
	}
	switch mode {
	case service.RestoreMerge:
		title, confirmation = "Слияние с закрытым профилем", "Объединить копию с профилем?"
		consequence = "Слияние сохраняет настройки назначения и более новые позиции и заметки."
	case service.RestoreReplace:
		title, confirmation = "Замена закрытого профиля", "Заменить данные профиля копией?"
		consequence = "Личные данные и настройки назначения будут заменены копией. Прежний профиль сохранится для отката."
	}
	m.openForm(title, []field{
		textField("source", "Файл резервной копии", "", "Состав копии будет показан перед восстановлением"),
		textField("target", targetLabel, "", targetHelp),
	}, func(values map[string]string) error {
		path, target := values["source"], values["target"]
		if strings.TrimSpace(path) == "" || strings.TrimSpace(target) == "" {
			return errors.New(m.tr("укажите файл копии и каталог назначения", "enter the backup file and destination directory", "сақтық көшірме файлын және мақсатты қалтаны көрсетіңіз"))
		}
		form := m.dialog
		m.mutate(func(ctx context.Context) (any, error) {
			file, err := openBackupSource(path)
			if err != nil {
				return nil, err
			}
			defer file.Close()
			digest := sha256.New()
			input := io.TeeReader(file, digest)
			var details service.RestorePreview
			if mode == "" {
				details.Backup, err = service.InspectBackup(ctx, input)
			} else {
				details, err = service.PreviewBackup(ctx, input, target)
				if err == nil && !details.TargetExists {
					err = errors.New("каталог закрытого профиля не найден")
				}
			}
			return backupPreview{details, digest.Sum(nil)}, err
		}, func(m *model, value any, err error) {
			if m.dialog != form {
				return
			}
			if err != nil {
				m.failure(err)
				return
			}
			preview := value.(backupPreview)
			help := backupCounts(preview.details.Backup) + "\n\nКаталог: " + target
			if mode != "" {
				help += "\n\n" + backupConflicts(preview.details.Conflicts) + "\n\n" + consequence
			}
			m.confirm(confirmation, help, func() {
				m.dialog = form
				m.finishRestore(path, target, mode, preview.digest, form)
			})
		})
		return nil
	})
}

func (m *model) finishRestore(path, target string, mode service.RestoreMode, expected []byte, form *dialog) {
	m.mutate(func(ctx context.Context) (any, error) {
		file, err := openBackupSource(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		digest := sha256.New()
		input := io.MultiReader(io.TeeReader(file, digest), backupDigestCheck{digest, expected})
		if mode != "" {
			return service.RestoreBackupToProfile(ctx, input, target, mode)
		}
		summary, err := service.RestoreBackup(ctx, input, target)
		return service.RestorePreview{Backup: summary}, err
	}, func(m *model, value any, err error) {
		if err != nil {
			m.failure(err)
			return
		}
		restored := value.(service.RestorePreview)
		if mode == "" {
			if m.dialog == form {
				m.dialog = nil
			}
			m.toast("Профиль восстановлен · "+backupCounts(restored.Backup), false)
			return
		}
		title := "Слияние завершено"
		if mode == service.RestoreReplace {
			title = "Замена завершена"
		}
		if m.dialog == form {
			m.dialog = &dialog{kind: "help", title: title, help: backupCounts(restored.Backup) + "\n\n" + backupConflicts(restored.Conflicts) + "\n\nПрежний профиль для отката:\n" + restored.PreviousProfile}
		} else {
			m.toast(title+" · прежний профиль: "+restored.PreviousProfile, false)
		}
	})
}

func openBackupSource(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("укажите обычный файл резервной копии")
	}
	return os.Open(path)
}

type backupDigestCheck struct {
	actual   hash.Hash
	expected []byte
}

// Read сверяет фактически прочитанную копию до того, как восстановление начнёт запись.
func (r backupDigestCheck) Read([]byte) (int, error) {
	if !bytes.Equal(r.actual.Sum(nil), r.expected) {
		return 0, errors.New("резервная копия изменилась после предпросмотра")
	}
	return 0, io.EOF
}

func backupCounts(s service.BackupSummary) string {
	return fmt.Sprintf("Книг: %d · Заметок: %d · Позиций: %d · Полок: %d · Связей: %d · Источников: %d · Ручных правок: %d · Обложек: %d", s.Books, s.Annotations, s.ReadingStates, s.Collections, s.Memberships, s.Sources, s.ManualMetadata, s.Covers)
}

func backupConflicts(c service.RestoreConflicts) string {
	settings := "совпадают"
	if c.Settings {
		settings = "различаются"
	}
	return fmt.Sprintf("Конфликты: заметки %d · позиции %d · полки %d · правки %d · обложки %d. Настройки %s.", c.Annotations, c.ReadingStates, c.Collections, c.ManualMetadata, c.Covers, settings)
}
