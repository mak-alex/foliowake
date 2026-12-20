package tui

import (
	"libreshelf/catalog"
	"libreshelf/config"
)

func (m *model) errorText(err error) string {
	if validation, ok := err.(*config.ValidationError); ok {
		return validation.Text(m.tr("ru", "en", "kk"))
	}
	// Keep wrapped service diagnostics intact; local validation uses these sentinels directly.
	switch err {
	case errExportNotRegular:
		return m.tr(errExportNotRegular.Error(), "the destination must be a regular file; links and directories are not replaced", "мақсатты файл кәдімгі файл болуы керек; сілтемелер мен бумалар ауыстырылмайды")
	case errExportOriginal:
		return m.tr(errExportOriginal.Error(), "the destination is the original book or archive", "мақсатты файл кітаптың түпнұсқасымен немесе архивпен бірдей")
	case errExportPrepared:
		return m.tr(errExportPrepared.Error(), "the destination is the prepared document", "мақсатты файл дайындалған құжатпен бірдей")
	case errExportChanged:
		return m.tr(errExportChanged.Error(), "the destination changed during export; try again", "экспорт кезінде мақсатты файл өзгерді; әрекетті қайталаңыз")
	case errExportMissing:
		return m.tr(errExportMissing.Error(), "the destination disappeared after confirmation; retry the export", "растаудан кейін мақсатты файл жоғалды; экспортты қайталаңыз")
	case catalog.ErrAnnotationTagLimit:
		return m.tr(catalog.ErrAnnotationTagLimit.Error(), "a note can have up to 16 tags", "жазбада 16 тегке дейін болуы мүмкін")
	case catalog.ErrInvalidAnnotationTag:
		return m.tr(catalog.ErrInvalidAnnotationTag.Error(), "a tag must contain no more than 48 characters, without commas or control characters", "тег үтірсіз және басқару таңбаларынсыз 48 таңбадан аспауы керек")
	case errSettingsExtraJSON:
		return m.tr(errSettingsExtraJSON.Error(), "a single JSON value is required", "бір JSON мәні қажет")
	default:
		return err.Error()
	}
}
