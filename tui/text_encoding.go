package tui

import (
	"context"
	"libreshelf/catalog"
	"libreshelf/service"
)

const inheritedTextEncoding = "Настройка профиля"

func (m *model) showTextEncoding(id string) {
	view := m.view
	m.enqueue("text-encoding", func(ctx context.Context) (any, error) {
		return m.app.Catalog.Get(ctx, id)
	}, func(m *model, value any, err error) {
		if m.view != view || m.dialog != nil {
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		record := value.(catalog.Record)
		if record.Format != "txt" && record.Format != "text" {
			m.toast("Выбор кодировки доступен для книг TXT", false)
			return
		}
		m.textEncodingForm(record)
	})
}

func (m *model) textEncodingForm(record catalog.Record) {
	current := record.TextEncoding
	if current == "" {
		current = inheritedTextEncoding
	}
	encoding := m.choiceField("encoding", "Кодировка книги", current, inheritedTextEncoding, "auto", "utf-8", "windows-1251", "utf-16le", "utf-16be")
	encoding.help += " · Изменение профиля действует после перезапуска"
	m.openForm("Кодировка TXT · "+record.Metadata.Title, []field{encoding}, func(values map[string]string) error {
		form := m.dialog
		choice := textEncodingValue(values["encoding"])
		m.mutate(func(ctx context.Context) (any, error) {
			return m.app.SetTextEncoding(ctx, record.ID, choice)
		}, func(m *model, _ any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			if m.dialog == form {
				m.dialog = nil
				if m.session.BookID == record.ID {
					m.openBook(record.ID, nil, "")
					return
				}
			}
			m.toast("Кодировка TXT сохранена · применяется при открытии книги", false)
		})
		return nil
	})
	form := m.dialog
	form.onPreview = func() error {
		selected := string(form.fields[0].value.runes)
		m.enqueue("text-encoding-preview", func(ctx context.Context) (any, error) {
			return m.app.PreviewTextEncoding(ctx, record.ID, textEncodingValue(selected))
		}, func(m *model, value any, err error) {
			if m.dialog != form || m.pending["mutation"] || string(form.fields[0].value.runes) != selected {
				return
			}
			if err != nil {
				m.failure(err)
				return
			}
			preview := value.(service.TextEncodingPreview)
			heading := "Определённая кодировка: " + preview.ResolvedEncoding
			if preview.Limited {
				heading += " · начало книги"
			}
			m.dialog = &dialog{kind: "help", title: "Предпросмотр кодировки", help: heading + "\n\n" + preview.Sample, parent: form}
		})
		return nil
	}
}

func textEncodingValue(value string) string {
	if value == inheritedTextEncoding {
		return ""
	}
	return value
}
