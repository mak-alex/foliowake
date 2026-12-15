package catalog

import (
	"errors"
	"path/filepath"
	"testing"

	"libreshelf/book"
	"libreshelf/source"
)

func TestStudyNoteScopeRevisionAndSnapshot(t *testing.T) {
	ctx := t.Context()
	open := func(path string) *Store {
		t.Helper()
		store, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	s := open(filepath.Join(t.TempDir(), "catalog.sqlite"))
	shelf, err := s.SaveCollection(ctx, Collection{Name: "Курс"})
	if err != nil {
		t.Fatal(err)
	}
	entry := source.Entry{SourceID: "public", Key: "atlas", Format: "epub", Metadata: book.Metadata{Title: "Атлас", Authors: []string{"Анна Лесная"}}}
	if err := s.UpsertBatch(ctx, []source.Entry{entry}, 1); err != nil {
		t.Fatal(err)
	}
	bookID := ID(entry.SourceID, entry.Key)
	sourceNote, err := s.AddAnnotation(ctx, bookID, Annotation{Kind: "highlight", Position: book.Position{Chapter: 2, Quote: "Свет в гавани"}})
	if err != nil {
		t.Fatal(err)
	}
	otherCtx := WithProfile(ctx, "other")
	otherNote, err := s.AddAnnotation(otherCtx, bookID, Annotation{Kind: "highlight", Position: book.Position{Quote: "Личная цитата второго профиля"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveStudyNote(ctx, shelf.ID, "", "Чужая цитата", "Закрытый текст", otherNote.ID, 0); !IsNotFound(err) {
		t.Fatalf("Цитата другого профиля доступна: %v", err)
	}
	note, err := s.SaveStudyNote(ctx, shelf.ID, "", "Морской курс", "Личная мысль", sourceNote.ID, 0)
	if err != nil || len(note.Citations) != 1 || note.Citations[0].Author != "Анна Лесная" || note.Citations[0].Chapter != 2 {
		t.Fatalf("Не сохранился источник: %+v, %v", note, err)
	}
	if _, err := s.StudyNote(otherCtx, shelf.ID, note.ID); !IsNotFound(err) {
		t.Fatalf("Конспект виден другому профилю: %v", err)
	}
	if _, err := s.SaveStudyNote(ctx, shelf.ID, note.ID, note.Title, "Новый текст", "", note.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveStudyNote(ctx, shelf.ID, note.ID, note.Title, "Устаревшая правка", "", note.Revision); !errors.Is(err, ErrStudyNoteConflict) {
		t.Fatalf("Ошибка устаревшего сохранения: %v", err)
	}
	shelf.Query = "q=atlas"
	if _, err := s.SaveCollection(ctx, shelf); err == nil {
		t.Fatal("Полка с конспектами исчезла при преобразовании в умную")
	}
	if err := s.DeleteAnnotation(ctx, sourceNote.ID); err != nil {
		t.Fatal(err)
	}
	backup, _, err := s.PersonalSnapshot(ctx, "", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	restored := open(filepath.Join(t.TempDir(), "restored.sqlite"))
	if err := restored.RestorePersonalData(ctx, backup); err != nil {
		t.Fatal(err)
	}
	got, err := restored.StudyNote(ctx, shelf.ID, note.ID)
	if err != nil || got.Body != "Новый текст" || len(got.Citations) != 1 || got.Citations[0].Quote != "Свет в гавани" || got.Citations[0].AnnotationID != sourceNote.ID {
		t.Fatalf("Резервная копия потеряла конспект или цитату: %+v, %v", got, err)
	}
	if err := s.DeleteCollection(ctx, shelf.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StudyNote(ctx, shelf.ID, note.ID); !IsNotFound(err) {
		t.Fatalf("Удалённый конспект остался доступен: %v", err)
	}
	if _, err := s.Get(ctx, bookID); err != nil {
		t.Fatal("Удаление полки затронуло книгу", err)
	}
}

func TestStudyNoteReceiptAndChangeCommitTogether(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "catalog.sqlite")
	open := func() *Store {
		t.Helper()
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	s := open()
	shelf, err := s.SaveCollection(ctx, Collection{Name: "Обычная полка"})
	if err != nil {
		t.Fatal(err)
	}
	start := StudyNoteMutation{NoteID: NewID(), OperationID: NewID(), Title: "Наблюдения", Body: "Исходный текст"}
	note, err := s.ApplyStudyNote(ctx, shelf.ID, true, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	replayed, err := s.ApplyStudyNote(ctx, shelf.ID, true, start)
	if err != nil || replayed.Revision != 1 || replayed.ID != note.ID || replayed.Body != note.Body {
		t.Fatalf("Повтор после перезапуска: %+v, %v", replayed, err)
	}
	other := WithProfile(ctx, "other")
	if _, err := s.ApplyStudyNote(other, shelf.ID, true, start); !IsNotFound(err) {
		t.Fatalf("Чужому профилю доступно подтверждение: %v", err)
	}
	otherShelf, err := s.SaveCollection(other, Collection{Name: "Чужая полка"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyStudyNote(other, otherShelf.ID, true, start); !errors.Is(err, ErrStudyNoteConflict) {
		t.Fatalf("Переиспользование чужого идентификатора: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_study_receipt BEFORE INSERT ON study_note_receipts
		BEGIN SELECT RAISE(ABORT,'receipt rejected for test'); END`); err != nil {
		t.Fatal(err)
	}
	edit := StudyNoteMutation{NoteID: note.ID, OperationID: NewID(), Title: note.Title, Body: "Офлайн-правка", Revision: note.Revision}
	if _, err := s.ApplyStudyNote(ctx, shelf.ID, false, edit); err == nil {
		t.Fatal("Правка подтвердилась без сохранения квитанции")
	}
	current, err := s.StudyNote(ctx, shelf.ID, note.ID)
	if err != nil || current.Revision != note.Revision || current.Body != note.Body {
		t.Fatalf("Неудачная транзакция изменила конспект: %+v, %v", current, err)
	}
	if _, err := s.db.ExecContext(ctx, `DROP TRIGGER reject_study_receipt`); err != nil {
		t.Fatal(err)
	}
	saved, err := s.ApplyStudyNote(ctx, shelf.ID, false, edit)
	if err != nil || saved.Revision != 2 || saved.Body != edit.Body {
		t.Fatalf("Повтор правки после отката: %+v, %v", saved, err)
	}
	legacy, err := s.SaveStudyNote(ctx, shelf.ID, note.ID, "Новый заголовок", "Правка старого клиента", "", saved.Revision)
	if err != nil || legacy.Revision != 3 {
		t.Fatalf("Старый клиент не сохранил правку: %+v, %v", legacy, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	replayed, err = s.ApplyStudyNote(ctx, shelf.ID, false, edit)
	if err != nil || replayed.Revision != 2 || replayed.Title != edit.Title || replayed.Body != edit.Body {
		t.Fatalf("Повтор после правки старого клиента и перезапуска: %+v, %v", replayed, err)
	}
	current, err = s.StudyNote(ctx, shelf.ID, note.ID)
	if err != nil || current.Revision != legacy.Revision || current.Title != legacy.Title || current.Body != legacy.Body {
		t.Fatalf("Повтор заместил позднюю правку: %+v, %v", current, err)
	}
	if _, err := s.ApplyStudyNote(other, shelf.ID, false, edit); !IsNotFound(err) {
		t.Fatalf("Чужому профилю доступна прежняя квитанция: %v", err)
	}
}
