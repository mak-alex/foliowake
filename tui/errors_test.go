package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"libreshelf/book"
	"libreshelf/catalog"
)

func TestLocalizedTerminalValidation(t *testing.T) {
	app, id := newApp(t)
	record, err := app.Catalog.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(record.Location.Path)
	if err != nil {
		t.Fatal(err)
	}
	save := tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone)
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			m := newModel(app, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.editAnnotationTags(catalog.Annotation{})
			m.dialog.fields[0].value = newInput(strings.Repeat("tag,", 16) + "another")
			m.dialogKey(save)
			if want := [3]string{"у записи допускается до 16 тегов", "a note can have up to 16 tags", "жазбада 16 тегке дейін болуы мүмкін"}[i]; m.dialog.err != want || len(m.tasks) != 0 {
				t.Fatalf("wrong tag limit or unwanted write: %q", m.dialog.err)
			}
			m.filterAnnotationTag()
			m.dialog.fields[0].value = newInput(strings.Repeat("я", 49))
			m.dialogKey(save)
			if want := [3]string{"тег должен содержать до 48 символов без запятых и управляющих символов", "a tag must contain no more than 48 characters, without commas or control characters", "тег үтірсіз және басқару таңбаларынсыз 48 таңбадан аспауы керек"}[i]; m.dialog.err != want || m.noteTag != "" {
				t.Fatalf("wrong tag validation or unwanted filter: %q", m.dialog.err)
			}
			m.settingsJSON("")
			m.dialog.editor = newInput(`{} {}`)
			m.dialogKey(save)
			if want := [3]string{"ожидается одно JSON-значение", "a single JSON value is required", "бір JSON мәні қажет"}[i]; m.dialog.err != want || m.settingsDirty {
				t.Fatalf("wrong JSON validation or changed settings: %q", m.dialog.err)
			}
			m.dialog.editor = newInput(`{"not_a_setting":7}`)
			m.dialogKey(save)
			if want := [3]string{"JSON настроек: ", "Settings JSON: ", "Баптаулар JSON: "}[i]; !strings.HasPrefix(m.dialog.err, want) || !strings.Contains(m.dialog.err, "not_a_setting") || m.settingsDirty {
				t.Fatalf("JSON diagnostic context lost: %q", m.dialog.err)
			}
			m.exportBookForm(id, record)
			m.dialog.fields[0].value = newInput(record.Location.Path)
			m.dialogKey(save)
			task := <-m.tasks
			value, err := task.run(task.ctx)
			task.cancel()
			task.done(m, value, err)
			if want := [3]string{"файл назначения совпадает с оригиналом книги или архивом", "the destination is the original book or archive", "мақсатты файл кітаптың түпнұсқасымен немесе архивпен бірдей"}[i]; err != errExportOriginal || m.status != want || !m.statusError || m.dialog.err != want {
				t.Fatalf("original-book error lost: %v %q", err, m.status)
			}
			wrapped := fmt.Errorf("external detail: %w", catalog.ErrInvalidAnnotationTag)
			if m.errorText(wrapped) != wrapped.Error() {
				t.Fatal("wrapped diagnostic lost")
			}
		})
	}
	got, err := os.ReadFile(record.Location.Path)
	if err != nil || string(got) != string(original) {
		t.Fatalf("original changed: %v", err)
	}
}

func TestSettingsValidationUsesCurrentLanguageAndKeepsDraft(t *testing.T) {
	for i, language := range []string{"ru", "en", "kk"} {
		t.Run(language, func(t *testing.T) {
			m := newModel(nil, nil, t.Context(), func() {})
			m.cfg.Appearance.Language = language
			m.settings.Reader.FontSize = 100
			m.settingsDirty = true
			m.saveSettings()
			want := [3]string{"размер шрифта: 12–48", "Font size: 12–48", "Қаріп өлшемі: 12–48"}[i]
			if m.status != want || !m.statusError || !m.settingsDirty || m.settings.Reader.FontSize != 100 || len(m.tasks) != 0 {
				t.Fatalf("unexpected validation result or draft changed: %q", m.status)
			}
		})
	}
}

func TestSourceValidationFeedbackKeepsRawWrapper(t *testing.T) {
	err := book.ValidateComicSeriesAliases([]book.ComicSeriesAlias{{Series: "Test"}})
	for i, language := range []string{"ru", "en", "kk"} {
		m := newModel(nil, nil, t.Context(), func() {})
		m.cfg.Appearance.Language = language
		m.failure(err)
		want := [3]string{"укажите вариант и название серии, до 128 символов каждое", "Enter the variant and series name, up to 128 characters each", "Нұсқа мен серия атауын көрсетіңіз, әрқайсысы 128 таңбадан аспауы тиіс"}[i]
		if m.status != want || !m.statusError {
			t.Fatalf("%s source feedback: %q", language, m.status)
		}
		wrapped := fmt.Errorf("raw source detail: %w", err)
		m.failure(wrapped)
		if m.status != wrapped.Error() {
			t.Fatal("source context was discarded")
		}
	}
}
