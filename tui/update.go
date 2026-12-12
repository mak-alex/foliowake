package tui

import (
	"context"
	"fmt"

	"libreshelf/internal/releaseupdate"
	"libreshelf/service"
)

// UpdateSelection связывает уже показанный выпуск с распакованной установкой.
type UpdateSelection struct {
	Directory string
	Release   releaseupdate.Result
}

type updateFlow struct {
	check          func(context.Context, string) (releaseupdate.Result, error)
	portableTarget func() (string, error)
	selected       *UpdateSelection
}

type updateOffer struct {
	UpdateSelection
	reason error
}

const updateGuidance = "Пакет Synology обновляется через Центр пакетов DSM. Если Foliowake установлен через менеджер пакетов, обновите его тем же менеджером."

func (m *model) checkUpdates() {
	m.choices("Проверка обновлений", "Запрашиваем последний стабильный выпуск GitHub Releases", []choice{{label: "Позже"}})
	waiting := m.dialog
	updates := m.updates
	if !m.enqueue("release-update", func(ctx context.Context) (any, error) {
		result, err := updates.check(ctx, service.Version)
		if err != nil {
			return nil, err
		}
		offer := updateOffer{UpdateSelection: UpdateSelection{Release: result}}
		if result.Newer && result.Package != nil && updates.portableTarget != nil && ctx.Err() == nil {
			offer.Directory, offer.reason = updates.portableTarget()
		}
		return offer, nil
	}, func(m *model, value any, err error) {
		current := &m.dialog
		for *current != nil && *current != waiting {
			current = &(*current).parent
		}
		if m.quitting || *current == nil {
			return
		}
		if err != nil {
			*current = &dialog{kind: "choices", title: "Не удалось проверить обновления", help: "Проверьте подключение и повторите запрос", choices: []choice{
				{label: "Повторить проверку", detail: err.Error(), action: m.checkUpdates},
				{label: "Позже"},
			}}
			return
		}
		*current = m.updateDialog(value.(updateOffer))
	}) {
		m.dialog = nil
	}
}

func (m *model) updateDialog(offer updateOffer) *dialog {
	result := offer.Release
	summary := fmt.Sprintf("Текущая версия: %s\nСтабильный выпуск: %s\n%s", service.Version, result.Version, result.URL)
	if !result.Newer {
		return &dialog{kind: "help", title: "Обновлений нет", help: summary}
	}
	if pkg := result.Package; pkg != nil {
		summary += fmt.Sprintf("\nПереносимый архив: %s (%d байт)", pkg.Name, pkg.Size)
	} else {
		summary += "\nВ выпуске нет совместимого переносимого архива для этой системы."
	}
	notes := result.Notes
	if notes == "" {
		notes = "Описание изменений отсутствует."
	}
	changes := summary + "\n\n" + notes
	menu := &dialog{kind: "choices", title: fmt.Sprintf("Обновление Foliowake %s → %s", service.Version, result.Version), help: "Что изменилось и как установить обновление"}
	menu.choices = []choice{{label: "Что изменилось", detail: changes, action: func() {
		m.dialog = &dialog{kind: "help", title: "Что изменилось", help: changes, parent: menu}
	}}}
	if offer.Directory != "" && offer.reason == nil {
		menu.choices = append(menu.choices, choice{label: "Обновить", detail: "Проверенный выпуск будет установлен штатным механизмом с сохранением снимка профиля.", action: func() {
			m.dialog = menu
			if m.settingsDirty || m.pending["mutation"] {
				m.toast("Сохраните настройки и дождитесь завершения изменений", true)
				return
			}
			m.confirm("Завершить работу и обновить Foliowake?", "Позиция чтения будет сохранена. После закрытия TUI начнётся проверка и установка выпуска.", func() {
				m.updates.selected = &offer.UpdateSelection
				m.startQuit()
			})
		}})
	} else {
		method := updateGuidance
		if offer.reason != nil {
			method = offer.reason.Error() + "\n\n" + method
		}
		menu.choices = append(menu.choices, choice{label: "Способ обновления", detail: method, action: func() {
			m.dialog = &dialog{kind: "help", title: "Способ обновления", help: method, parent: menu}
		}})
	}
	menu.choices = append(menu.choices, choice{label: "Позже"})
	return menu
}
