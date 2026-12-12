package tui

import (
	"context"
	"libreshelf/catalog"
	"strings"
)

func (m *model) editAnnotationTags(annotation catalog.Annotation) {
	m.openForm("Теги заметки", []field{
		textField("tags", "Теги", strings.Join(annotation.Tags, ", "), "Теги разделяются запятыми: до 16 тегов, до 48 символов в каждом"),
	}, func(values map[string]string) error {
		tags, err := catalog.NormalizeAnnotationTags(strings.Split(values["tags"], ","))
		if err != nil {
			return err
		}
		form := m.dialog
		m.mutate(func(ctx context.Context) (any, error) {
			current, err := m.app.Catalog.GetAnnotation(ctx, annotation.ID)
			if err != nil {
				return nil, err
			}
			current.Tags = tags
			return m.app.Catalog.UpdateAnnotation(ctx, annotation.ID, current)
		}, func(m *model, _ any, err error) {
			if err != nil {
				m.failure(err)
				return
			}
			if m.dialog == form {
				m.dialog = nil
			}
			m.toast("Теги заметки сохранены", false)
			m.refreshNotes()
			m.refreshBookAnnotations()
		})
		return nil
	})
}

func (m *model) filterAnnotationTag() {
	m.openForm("Отбор заметок по тегу", []field{
		textField("tag", "Точный тег", m.noteTag, "Пустое поле снимает ограничение по тегу"),
	}, func(values map[string]string) error {
		tags, err := catalog.NormalizeAnnotationTags([]string{values["tag"]})
		if err != nil {
			return err
		}
		m.noteTag = ""
		if len(tags) > 0 {
			m.noteTag = tags[0]
		}
		m.selection[notesView] = 0
		m.dialog = nil
		m.refreshNotes()
		return nil
	})
}
