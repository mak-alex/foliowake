package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"libreshelf/service"
	"os"
	"strings"
)

var (
	errBackupNotRegular    = errors.New("укажите обычный файл резервной копии")
	errBackupChanged       = errors.New("резервная копия изменилась после предпросмотра")
	errBackupTargetMissing = errors.New("каталог закрытого профиля не найден")
)

func (m *model) backupFailure(err error) {
	switch {
	case errors.Is(err, errBackupNotRegular):
		m.failure(errors.New(m.tr(errBackupNotRegular.Error(), "select a regular backup file", "кәдімгі резервтік көшірме файлын таңдаңыз")))
	case errors.Is(err, errBackupChanged):
		m.failure(errors.New(m.tr(errBackupChanged.Error(), "the backup changed after preview", "резервтік көшірме алдын ала қараудан кейін өзгерді")))
	case errors.Is(err, errBackupTargetMissing):
		m.failure(errors.New(m.tr(errBackupTargetMissing.Error(), "closed profile directory not found", "жабық профиль бумасы табылмады")))
	default:
		m.failure(err)
	}
}

func (m *model) backupMenu() {
	m.choices(m.tr("Резервная копия и восстановление", "Backup and restore", "Резервтік көшірме және қалпына келтіру"), m.tr("↑/↓ — выбрать · Enter — открыть", "↑/↓ — select · Enter — open", "↑/↓ — таңдау · Enter — ашу"), []choice{
		{label: m.tr("Создать резервную копию", "Create backup", "Резервтік көшірме жасау"), action: m.backupForm},
		{label: m.tr("Восстановить отдельный профиль", "Restore a separate profile", "Бөлек профильді қалпына келтіру"), action: func() { m.restoreForm("") }},
		{label: m.tr("Объединить с закрытым профилем", "Merge into a closed profile", "Жабық профильмен біріктіру"), action: func() { m.restoreForm(service.RestoreMerge) }},
		{label: m.tr("Заменить данные закрытого профиля", "Replace data in a closed profile", "Жабық профиль деректерін ауыстыру"), action: func() { m.restoreForm(service.RestoreReplace) }},
	})
}

func (m *model) backupForm() {
	m.openForm(m.tr("Новый файл резервной копии", "New backup file", "Жаңа резервтік көшірме файлы"), []field{
		textField("path", m.tr("Путь к файлу копии", "Backup file path", "Көшірме файлының жолы"), "", m.tr("Копия содержит личные данные и настройки", "The backup contains personal data and settings", "Көшірмеде жеке деректер мен баптаулар бар")),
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
				m.backupFailure(err)
				return
			}
			if m.dialog == form {
				m.dialog = nil
			}
			m.toast(m.tr("Резервная копия сохранена · ", "Backup saved · ", "Резервтік көшірме сақталды · ")+m.backupCounts(value.(service.BackupSummary)), false)
		})
		return nil
	})
}

type backupPreview struct {
	details service.RestorePreview
	digest  []byte
}

func (m *model) restoreForm(mode service.RestoreMode) {
	title, confirmation := m.tr("Восстановление отдельного профиля", "Restore a separate profile", "Бөлек профильді қалпына келтіру"), m.tr("Восстановить отдельный профиль?", "Restore a separate profile?", "Бөлек профиль қалпына келтірілсін бе?")
	targetLabel, targetHelp := m.tr("Новый каталог профиля", "New profile directory", "Жаңа профиль бумасы"), m.tr("Родительский каталог должен существовать", "The parent directory must exist", "Жоғарғы каталог болуы керек")
	var consequence string
	if mode != "" {
		targetLabel, targetHelp = m.tr("Каталог закрытого профиля", "Closed profile directory", "Жабық профиль бумасы"), m.tr("Завершите работу LibreShelf с этим профилем", "Close LibreShelf using this profile", "Осы профильдегі LibreShelf қолданбасын жабыңыз")
	}
	switch mode {
	case service.RestoreMerge:
		title, confirmation = m.tr("Слияние с закрытым профилем", "Merge with a closed profile", "Жабық профильмен біріктіру"), m.tr("Объединить копию с профилем?", "Merge the backup with the profile?", "Көшірме профильмен біріктірілсін бе?")
		consequence = m.tr("Слияние сохраняет настройки назначения и более новые позиции и заметки.", "Merging preserves destination settings and newer positions and notes.", "Біріктіру мақсатты баптауларды, жаңа оқу орындары мен жазбаларды сақтайды.")
	case service.RestoreReplace:
		title, confirmation = m.tr("Замена закрытого профиля", "Replace a closed profile", "Жабық профильді ауыстыру"), m.tr("Заменить данные профиля копией?", "Replace profile data with the backup?", "Профиль деректері көшірмемен ауыстырылсын ба?")
		consequence = m.tr("Личные данные и настройки назначения будут заменены копией. Прежний профиль сохранится для отката.", "Destination data and settings will be replaced with the backup. The old profile is preserved for recovery.", "Мақсатты деректер мен баптаулар көшірмемен ауыстырылады. Алдыңғы профиль қалпына келтіру үшін сақталады.")
	}
	m.openForm(title, []field{
		textField("source", m.tr("Файл резервной копии", "Backup file", "Резервтік көшірме файлы"), "", m.tr("Состав копии будет показан перед восстановлением", "The backup contents are shown before restoration", "Көшірме мазмұны қалпына келтіру алдында көрсетіледі")),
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
					err = errBackupTargetMissing
				}
			}
			return backupPreview{details, digest.Sum(nil)}, err
		}, func(m *model, value any, err error) {
			if m.dialog != form {
				return
			}
			if err != nil {
				m.backupFailure(err)
				return
			}
			preview := value.(backupPreview)
			help := m.backupCounts(preview.details.Backup) + m.tr("\n\nКаталог: ", "\n\nDirectory: ", "\n\nБума: ") + target
			if mode != "" {
				help += "\n\n" + m.backupConflicts(preview.details.Conflicts) + "\n\n" + consequence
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
			m.backupFailure(err)
			return
		}
		restored := value.(service.RestorePreview)
		if mode == "" {
			if m.dialog == form {
				m.dialog = nil
			}
			m.toast(m.tr("Профиль восстановлен · ", "Profile restored · ", "Профиль қалпына келтірілді · ")+m.backupCounts(restored.Backup), false)
			return
		}
		title := m.tr("Слияние завершено", "Merge completed", "Біріктіру аяқталды")
		if mode == service.RestoreReplace {
			title = m.tr("Замена завершена", "Replacement completed", "Ауыстыру аяқталды")
		}
		if m.dialog == form {
			m.dialog = &dialog{kind: "help", title: title, help: m.backupCounts(restored.Backup) + "\n\n" + m.backupConflicts(restored.Conflicts) + m.tr("\n\nПрежний профиль для отката:\n", "\n\nPrevious profile for recovery:\n", "\n\nҚалпына келтіруге арналған алдыңғы профиль:\n") + restored.PreviousProfile}
		} else {
			m.toast(title+m.tr(" · прежний профиль: ", " · previous profile: ", " · алдыңғы профиль: ")+restored.PreviousProfile, false)
		}
	})
}

func openBackupSource(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errBackupNotRegular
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
		return 0, errBackupChanged
	}
	return 0, io.EOF
}

func (m *model) backupCounts(s service.BackupSummary) string {
	return m.formatNumbers(m.tr("Книг: %d · Заметок: %d · Позиций: %d · Полок: %d · Связей: %d · Источников: %d · Ручных правок: %d · Обложек: %d", "Books: %d · Notes: %d · Positions: %d · Shelves: %d · Links: %d · Sources: %d · Manual edits: %d · Covers: %d", "Кітаптар: %d · Жазбалар: %d · Оқу орындары: %d · Сөрелер: %d · Байланыстар: %d · Дереккөздер: %d · Қолмен түзетулер: %d · Мұқабалар: %d"), s.Books, s.Annotations, s.ReadingStates, s.Collections, s.Memberships, s.Sources, s.ManualMetadata, s.Covers)
}

func (m *model) backupConflicts(c service.RestoreConflicts) string {
	settings := m.tr("совпадают", "match", "сәйкес келеді")
	if c.Settings {
		settings = m.tr("различаются", "differ", "ерекшеленеді")
	}
	return m.formatNumbers(m.tr("Конфликты: заметки %d · позиции %d · полки %d · правки %d · обложки %d. Настройки %s.", "Conflicts: notes %d · positions %d · shelves %d · edits %d · covers %d. Settings %s.", "Қайшылықтар: жазбалар %d · оқу орындары %d · сөрелер %d · түзетулер %d · мұқабалар %d. Баптаулар %s."), c.Annotations, c.ReadingStates, c.Collections, c.ManualMetadata, c.Covers, settings)
}
