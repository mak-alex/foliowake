package tui

import (
	"fmt"
	"libreshelf/catalog"
	"strings"
)

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func toggle(values []string, value string) []string {
	var result []string
	found := false
	for _, v := range values {
		if v == value {
			found = true
		} else {
			result = append(result, v)
		}
	}
	if !found {
		result = append(result, value)
	}
	return result
}

// facetPicker использует обнаруженные значения и сохраняет остальные условия запроса.
func (m *model) facetPicker(kind string) {
	if m.pending["facets"] && m.facets.Languages == nil {
		m.toast(m.tr("Фильтры каталога ещё загружаются", "Catalog filters are still loading", "Каталог сүзгілері әлі жүктеліп жатыр"), false)
		return
	}
	var facets []catalog.Facet
	var active []string
	title := ""
	switch kind {
	case "genres":
		facets = m.facets.Genres
		active = m.query.Genres
		title = m.tr("Жанры", "Genres", "Жанрлар")
	case "formats":
		facets = m.facets.Formats
		active = m.query.Formats
		title = m.tr("Форматы", "Formats", "Пішімдер")
	case "languages":
		facets = m.facets.Languages
		active = m.query.Languages
		if len(active) == 0 && !m.allLanguages {
			active = m.cfg.Library.Languages
		}
		title = m.tr("Языки коллекции", "Collection languages", "Жинақ тілдері")
	case "sources":
		facets = m.facets.Sources
		active = []string{m.query.SourceID}
		title = m.tr("Источники", "Sources", "Дереккөздер")
	}
	items := []choice{{label: m.tr("Снять ограничение", "Clear filter", "Сүзгіні алып тастау"), action: func() {
		switch kind {
		case "genres":
			m.query.Genres = nil
		case "formats":
			m.query.Formats = nil
		case "languages":
			m.query.Languages = nil
			m.allLanguages = true
		case "sources":
			m.query.SourceID = ""
		}
		m.query.Offset = 0
		m.show(libraryView)
	}}}
	for index, facet := range facets {
		f := facet
		row := index + 1
		marker := "[ ] "
		if contains(active, f.Value) {
			marker = "[✓] "
		}
		label := f.Label
		if kind == "genres" {
			label = m.genreLabel(f.Value, f.Label)
		}
		if label == "" {
			label = f.Value
		}
		items = append(items, choice{label: fmt.Sprintf("%s%s · %d", marker, label, f.Count), detail: m.tr("Исходное значение: ", "Original value: ", "Бастапқы мән: ") + f.Value, action: func() {
			switch kind {
			case "genres":
				m.query.Genres = toggle(m.query.Genres, f.Value)
			case "formats":
				m.query.Formats = toggle(m.query.Formats, f.Value)
			case "languages":
				values := m.query.Languages
				if len(values) == 0 && !m.allLanguages {
					values = m.cfg.Library.Languages
				}
				m.query.Languages = toggle(values, f.Value)
				m.allLanguages = len(m.query.Languages) == 0
			case "sources":
				m.query.SourceID = f.Value
				m.query.Offset = 0
				m.show(libraryView)
				return
			}
			m.query.Offset = 0
			m.refreshLibrary()
			m.facetPicker(kind)
			if m.dialog != nil && row < len(m.dialog.choices) {
				m.dialog.index = row
			}
		}})
	}
	m.choices(title, m.tr("Enter отмечает значение · условия разных групп объединяются · Esc закрывает", "Enter selects a value · filters combine across groups · Esc closes", "Enter мәнді таңдайды · топтар сүзгілері біріктіріледі · Esc жабады"), items)
}

// genreLabel preserves supplied labels that differ from the default catalog label.
func (m *model) genreLabel(value, supplied string) string {
	library := m.cfg.Library
	if custom := strings.TrimSpace(library.GenreMapping[value]); custom != "" {
		return custom
	}
	if supplied != "" && supplied != value && supplied != library.GenreLabel(value) {
		return supplied
	}
	return library.GenreLabelIn(value, m.tr("ru", "en", "kk"))
}
