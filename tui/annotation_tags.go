package tui

import (
	"context"
	"libreshelf/catalog"
	"strings"
)

func (m *model) editAnnotationTags(annotation catalog.Annotation) {
	m.openForm(m.tr("Теги заметки", "Note tags", "Жазба тегтері"), []field{
		textField("tags", m.tr("Теги", "Tags", "Тегтер"), strings.Join(annotation.Tags, ", "), m.tr("Теги разделяются запятыми: до 16 тегов, до 48 символов в каждом", "Separate tags with commas: up to 16 tags, up to 48 characters each", "Тегтерді үтірмен бөліңіз: 16 тегке дейін, әрқайсысында 48 таңбаға дейін")),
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
			m.toast(m.tr("Теги заметки сохранены", "Note tags saved", "Жазба тегтері сақталды"), false)
			m.refreshNotes()
			m.refreshBookAnnotations()
		})
		return nil
	})
}

func (m *model) filterAnnotationTag() {
	m.openForm(m.tr("Отбор заметок по тегу", "Filter notes by tag", "Жазбаларды тег бойынша сүзу"), []field{
		textField("tag", m.tr("Точный тег", "Exact tag", "Нақты тег"), m.noteTag, m.tr("Пустое поле снимает ограничение по тегу", "Leave blank to clear the tag filter", "Бос қалса, тег сүзгісі алынып тасталады")),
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
