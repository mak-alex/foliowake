package tui

import (
	"context"
	"testing"
)

func TestCommonNoticesUseInterfaceLanguage(t *testing.T) {
	for _, labels := range []struct {
		language, queue, pending, quit, unsaved, quitSettings, settingsHelp, chooseBook string
	}{
		{"ru", "Очередь занята; повторите действие", "Предыдущее изменение ещё сохраняется", "Завершить работу?", "Несохранённое содержимое формы будет потеряно.", "Завершить без сохранения настроек?", "Ctrl+S сохраняет изменения настроек.", "Выберите книгу и нажмите Enter"},
		{"en", "The queue is busy; retry the action", "The previous change is still being saved", "Exit Foliowake?", "Unsaved form contents will be lost.", "Exit without saving settings?", "Ctrl+S saves the settings changes.", "Select a book and press Enter"},
		{"kk", "Кезек бос емес; әрекетті қайталаңыз", "Алдыңғы өзгеріс әлі сақталып жатыр", "Foliowake қолданбасын жабу керек пе?", "Нысанның сақталмаған мазмұны жоғалады.", "Баптауларды сақтамай шығу керек пе?", "Ctrl+S баптаулардағы өзгерістерді сақтайды.", "Кітапты таңдап, Enter пернесін басыңыз"},
	} {
		t.Run(labels.language, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := newModel(nil, nil, ctx, cancel)
			m.cfg.Appearance.Language = labels.language
			for range cap(m.tasks) {
				m.tasks <- work{}
			}
			if m.enqueue("test", nil, nil) || m.status != labels.queue || !m.statusError {
				t.Fatalf("queue notice = %q, want %q", m.status, labels.queue)
			}
			m.pending["mutation"] = true
			m.mutate(nil, nil)
			if m.status != labels.pending || m.statusError {
				t.Fatalf("pending notice = %q, want %q", m.status, labels.pending)
			}
			form := &dialog{kind: "form"}
			m.dialog = form
			m.quit()
			if m.dialog.parent != form || m.dialog.title != labels.quit || m.dialog.help != labels.unsaved || m.quitting {
				t.Fatalf("wrong unsaved confirmation: %+v", m.dialog)
			}
			m.dialog = nil
			m.settingsDirty = true
			m.quit()
			if m.dialog.title != labels.quitSettings || m.dialog.help != labels.settingsHelp || m.quitting {
				t.Fatalf("wrong unsaved settings confirmation: %+v", m.dialog)
			}
			m.show(readerView)
			if m.status != labels.chooseBook || m.statusError {
				t.Fatalf("reader hint = %q, want %q", m.status, labels.chooseBook)
			}
		})
	}
}
