package tui

import (
	"context"
	"libreshelf/catalog"
	"libreshelf/service"
)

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
			m.toast(m.tr("Выбор кодировки доступен для книг TXT", "Encoding selection is available for TXT books", "Кодтауды таңдау TXT кітаптары үшін қолжетімді"), false)
			return
		}
		m.textEncodingForm(record)
	})
}

func (m *model) textEncodingForm(record catalog.Record) {
	inherited := m.tr("Настройка профиля", "Profile setting", "Профиль баптауы")
	current := record.TextEncoding
	if current == "" {
		current = inherited
	}
	encoding := m.choiceField("encoding", m.tr("Кодировка книги", "Book encoding", "Кітап кодтауы"), current, inherited, "auto", "utf-8", "windows-1251", "utf-16le", "utf-16be")
	encoding.help += m.tr(" · Изменение профиля действует после перезапуска", " · Profile changes apply after restart", " · Профиль өзгерістері қайта іске қосқаннан кейін қолданылады")
	m.openForm(m.tr("Кодировка TXT · ", "TXT encoding · ", "TXT кодтауы · ")+record.Metadata.Title, []field{encoding}, func(values map[string]string) error {
		form := m.dialog
		choice := textEncodingValue(values["encoding"], inherited)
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
			m.toast(m.tr("Кодировка TXT сохранена · применяется при открытии книги", "TXT encoding saved · applies when opening the book", "TXT кодтауы сақталды · кітап ашылғанда қолданылады"), false)
		})
		return nil
	})
	form := m.dialog
	form.onPreview = func() error {
		selected := string(form.fields[0].value.runes)
		m.enqueue("text-encoding-preview", func(ctx context.Context) (any, error) {
			return m.app.PreviewTextEncoding(ctx, record.ID, textEncodingValue(selected, inherited))
		}, func(m *model, value any, err error) {
			if m.dialog != form || m.pending["mutation"] || string(form.fields[0].value.runes) != selected {
				return
			}
			if err != nil {
				m.failure(err)
				return
			}
			preview := value.(service.TextEncodingPreview)
			heading := m.tr("Определённая кодировка: ", "Detected encoding: ", "Анықталған кодтау: ") + preview.ResolvedEncoding
			if preview.Limited {
				heading += m.tr(" · начало книги", " · beginning of the book", " · кітаптың басы")
			}
			m.dialog = &dialog{kind: "help", title: m.tr("Предпросмотр кодировки", "Encoding preview", "Кодтауды алдын ала қарау"), help: heading + "\n\n" + preview.Sample, parent: form}
		})
		return nil
	}
}

func textEncodingValue(value, inherited string) string {
	if value == inherited {
		return ""
	}
	return value
}
