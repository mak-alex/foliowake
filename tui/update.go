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
	translate      func(preference, ru, en, kk string) string
}

type updateOffer struct {
	UpdateSelection
	reason error
}

func (m *model) updateText(ru, en, kk string) string {
	if m.updates != nil && m.updates.translate != nil {
		return m.updates.translate(m.cfg.Appearance.Language, ru, en, kk)
	}
	return ru
}

func (m *model) checkUpdates() {
	tr := m.updateText
	m.choices(tr("Проверка обновлений", "Checking for updates", "Жаңартуларды тексеру"), tr("Запрашиваем последний стабильный выпуск GitHub Releases", "Looking for the latest stable GitHub release", "GitHub сайтынан соңғы тұрақты шығарылым ізделуде"), []choice{{label: tr("Позже", "Later", "Кейін")}})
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
			*current = &dialog{kind: "choices", title: tr("Не удалось проверить обновления", "Could not check for updates", "Жаңартуларды тексеру мүмкін болмады"), help: tr("Проверьте подключение и повторите запрос", "Check your connection and try again", "Қосылымды тексеріп, қайта көріңіз"), choices: []choice{
				{label: tr("Повторить проверку", "Retry check", "Қайта тексеру"), detail: err.Error(), action: m.checkUpdates},
				{label: tr("Позже", "Later", "Кейін")},
			}}
			return
		}
		*current = m.updateDialog(value.(updateOffer))
	}) {
		m.dialog = nil
	}
}

func (m *model) updateDialog(offer updateOffer) *dialog {
	tr := m.updateText
	result := offer.Release
	summary := fmt.Sprintf(tr("Текущая версия: %s\nСтабильный выпуск: %s\n%s", "Current version: %s\nStable release: %s\n%s", "Ағымдағы нұсқа: %s\nТұрақты шығарылым: %s\n%s"), service.Version, result.Version, result.URL)
	if !result.Newer {
		return &dialog{kind: "help", title: tr("Обновлений нет", "No updates available", "Жаңарту жоқ"), help: summary}
	}
	if pkg := result.Package; pkg != nil {
		summary += fmt.Sprintf(tr("\nПереносимый архив: %s (%d байт)", "\nPortable archive: %s (%d bytes)", "\nТасымалды мұрағат: %s (%d байт)"), pkg.Name, pkg.Size)
	} else {
		summary += tr("\nВ выпуске нет совместимого переносимого архива для этой системы.", "\nThis release has no compatible portable archive for your system.", "\nБұл шығарылымда жүйеңізге үйлесімді тасымалды мұрағат жоқ.")
	}
	notes := result.Notes
	if notes == "" {
		notes = tr("Описание изменений отсутствует.", "No release notes are available.", "Өзгерістер сипаттамасы жоқ.")
	}
	changes := summary + "\n\n" + notes
	menu := &dialog{kind: "choices", title: fmt.Sprintf(tr("Обновление Foliowake %s → %s", "Foliowake update %s → %s", "Foliowake жаңартуы %s → %s"), service.Version, result.Version), help: tr("Что изменилось и как установить обновление", "What changed and how to install the update", "Өзгерістер және жаңартуды орнату жолы")}
	menu.choices = []choice{{label: tr("Что изменилось", "What changed", "Не өзгерді"), detail: changes, action: func() {
		m.dialog = &dialog{kind: "help", title: tr("Что изменилось", "What changed", "Не өзгерді"), help: changes, parent: menu}
	}}}
	if offer.Directory != "" && offer.reason == nil {
		menu.choices = append(menu.choices, choice{label: tr("Обновить", "Update", "Жаңарту"), detail: tr("Проверенный выпуск будет установлен штатным механизмом с сохранением снимка профиля.", "The verified release will be installed with a profile snapshot.", "Тексерілген шығарылым орнатылып, профильдің сақтық көшірмесі жасалады."), action: func() {
			m.dialog = menu
			if m.settingsDirty || m.pending["mutation"] {
				m.toast(tr("Сохраните настройки и дождитесь завершения изменений", "Save settings and wait for changes to finish", "Баптауларды сақтап, өзгерістердің аяқталуын күтіңіз"), true)
				return
			}
			m.confirm(tr("Завершить работу и обновить Foliowake?", "Quit and update Foliowake?", "Foliowake қолданбасын жауып, жаңарту керек пе?"), tr("Позиция чтения будет сохранена. После закрытия TUI начнётся проверка и установка выпуска.", "Your reading position will be saved. The release will be verified and installed after the terminal interface closes.", "Оқу орны сақталады. Терминал интерфейсі жабылғаннан кейін шығарылым тексеріліп, орнатылады."), func() {
				m.updates.selected = &offer.UpdateSelection
				m.startQuit()
			})
		}})
	} else {
		method := tr(
			"Пакет Synology обновляется через Центр пакетов DSM. Если Foliowake установлен через менеджер пакетов, обновите его тем же менеджером.",
			"Update the Synology package in DSM Package Center. If you installed Foliowake with a package manager, update it with the same manager.",
			"Synology бумасын DSM бумалар орталығында жаңартыңыз. Foliowake бума менеджері арқылы орнатылса, оны сол менеджер арқылы жаңартыңыз.",
		)
		if offer.reason != nil {
			method = offer.reason.Error() + "\n\n" + method
		}
		menu.choices = append(menu.choices, choice{label: tr("Способ обновления", "How to update", "Жаңарту жолы"), detail: method, action: func() {
			m.dialog = &dialog{kind: "help", title: tr("Способ обновления", "How to update", "Жаңарту жолы"), help: method, parent: menu}
		}})
	}
	menu.choices = append(menu.choices, choice{label: tr("Позже", "Later", "Кейін")})
	return menu
}
