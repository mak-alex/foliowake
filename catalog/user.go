package catalog

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"libreshelf/book"
	"strings"
	"time"
	"unicode"
)

func ensureAnnotationFields(ctx context.Context, db *sql.DB) error {
	for _, field := range []struct{ name, declaration string }{
		{"tags", "TEXT NOT NULL DEFAULT '[]'"}, {"review", "TEXT"},
	} {
		var present bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('annotations') WHERE name=?)`, field.name).Scan(&present); err != nil {
			return err
		}
		if !present {
			if _, err := db.ExecContext(ctx, `ALTER TABLE annotations ADD COLUMN `+field.name+" "+field.declaration); err != nil {
				return err
			}
		}
	}
	return nil
}

// Annotation tag validation errors are returned before applying changes.
var (
	ErrAnnotationTagLimit   = errors.New("у записи допускается до 16 тегов")
	ErrInvalidAnnotationTag = errors.New("тег должен содержать до 48 символов без запятых и управляющих символов")
)

// NormalizeAnnotationTags сохраняет написание первого вхождения каждого тега.
func NormalizeAnnotationTags(input []string) ([]string, error) {
	if len(input) > 16 {
		return nil, ErrAnnotationTagLimit
	}
	tags := make([]string, 0, len(input))
	seen := map[string]bool{}
	for _, raw := range input {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if len([]rune(tag)) > 48 || strings.ContainsRune(tag, ',') || strings.ContainsFunc(tag, unicode.IsControl) {
			return nil, ErrInvalidAnnotationTag
		}
		key := strings.ToLower(tag)
		if !seen[key] {
			tags = append(tags, tag)
			seen[key] = true
		}
	}
	return tags, nil
}

const annotationColumns = `a.id,a.book_id,b.title,b.author_text,b.format,a.kind,a.title,a.text,a.color,a.tags,a.position,a.created_at,a.updated_at,a.review`

func scanAnnotation(row scanner) (Annotation, error) {
	var a Annotation
	var tags, position string
	var review sql.NullString
	err := row.Scan(&a.ID, &a.BookID, &a.BookTitle, &a.BookAuthor, &a.BookFormat, &a.Kind, &a.Title, &a.Text, &a.Color, &tags, &position, &a.CreatedAt, &a.UpdatedAt, &review)
	if err == nil {
		err = json.Unmarshal([]byte(tags), &a.Tags)
	}
	if len(a.Tags) == 0 {
		a.Tags = nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(position), &a.Position)
	}
	if err == nil && review.Valid {
		err = json.Unmarshal([]byte(review.String), &a.Review)
	}
	return a, err
}

func annotationReview(card *book.ReviewCard) (sql.NullString, error) {
	if !card.Valid() {
		return sql.NullString{}, errors.New("некорректная карточка повторения")
	}
	if card == nil {
		return sql.NullString{}, nil
	}
	raw, err := json.Marshal(card)
	return sql.NullString{String: string(raw), Valid: true}, err
}

// GetAnnotation читает одну пользовательскую запись вместе с названием книги.
func (s *Store) GetAnnotation(ctx context.Context, id string) (Annotation, error) {
	return scanAnnotation(s.db.QueryRowContext(ctx, `SELECT `+annotationColumns+` FROM annotations a JOIN books b ON b.id=a.book_id WHERE a.id=? AND a.account_id=?`, id, ProfileID(ctx)))
}

// UpdateAnnotation изменяет содержание существующей записи, сохраняя её идентичность и дату создания.
func (s *Store) UpdateAnnotation(ctx context.Context, id string, a Annotation) (Annotation, error) {
	return s.UpdateAnnotationCompare(ctx, id, a, nil)
}

// ErrAnnotationConflict означает, что заметка обновилась на другом устройстве.
var ErrAnnotationConflict = errors.New("заметка уже изменена в другом сеансе")

var errAnnotationGeometry = errors.New("пометка должна находиться на странице этой версии PDF")

func validAnnotationGeometry(a Annotation, format string) bool {
	return !a.Position.HasPDFGeometry() || (a.Kind == "note" && format == "pdf" && a.Position.ValidPDFGeometry())
}

// UpdateAnnotationCompare сохраняет запись только для совпадающей версии синхронизации.
func (s *Store) UpdateAnnotationCompare(ctx context.Context, id string, a Annotation, base *int64) (Annotation, error) {
	switch a.Kind {
	case "bookmark", "note", "highlight":
	default:
		return a, errors.New("неизвестный тип заметки")
	}
	if len(a.Title) > 4096 || len(a.Text) > 1<<20 {
		return a, errors.New("заметка превышает допустимый размер")
	}
	if a.Position.Chapter < 0 || a.Position.Block < 0 || a.Position.Page < 0 || a.Position.Fraction < 0 || a.Position.Fraction > 1 {
		return a, errors.New("неверная позиция заметки")
	}
	tags, err := NormalizeAnnotationTags(a.Tags)
	if err != nil {
		return a, err
	}
	review, err := annotationReview(a.Review)
	if err != nil {
		return a, err
	}
	tagData, _ := json.Marshal(tags)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.GetAnnotation(ctx, id)
	if err != nil {
		return a, err
	}
	// Старые клиенты правят комментарий, не передавая геометрию.
	if current.Position.HasPDFGeometry() && !a.Position.HasPDFGeometry() {
		a.Position = current.Position
	}
	if !validAnnotationGeometry(a, current.BookFormat) {
		return a, errAnnotationGeometry
	}
	p, _ := json.Marshal(a.Position)
	res, err := s.db.ExecContext(ctx, `UPDATE annotations SET kind=?,title=?,text=?,color=?,tags=?,position=?,review=COALESCE(?,review),updated_at=MAX(updated_at+1,?)
		WHERE id=? AND account_id=? AND (? IS NULL OR updated_at=?)`, a.Kind, a.Title, a.Text, a.Color,
		string(tagData), string(p), review, time.Now().UnixMilli(), id, ProfileID(ctx), base, base)
	if err != nil {
		return a, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return a, err
	}
	current, err = s.GetAnnotation(ctx, id)
	if err == nil && n == 0 {
		err = ErrAnnotationConflict
	}
	return current, err
}

// SetAnnotationPosition меняет привязку заметки, не перезаписывая её текст и оформление.
func (s *Store) SetAnnotationPosition(ctx context.Context, id string, position book.Position) error {
	if position.ContentID == "" || position.Chapter < 0 || position.Block < 0 || position.Offset < 0 || position.Page < 0 || position.Fraction < 0 || position.Fraction > 1 {
		return errors.New("неверная позиция заметки")
	}
	p, err := json.Marshal(position)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.GetAnnotation(ctx, id)
	if err != nil {
		return err
	}
	if current.Position.HasPDFGeometry() || position.HasPDFGeometry() {
		return errAnnotationGeometry
	}
	res, err := s.db.ExecContext(ctx, `UPDATE annotations SET position=?,updated_at=MAX(updated_at+1,?) WHERE id=? AND account_id=?`, string(p), time.Now().UnixMilli(), id, ProfileID(ctx))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

// ErrPositionConflict сообщает, что позиция изменилась после чтения состояния.
var ErrPositionConflict = errors.New("позиция уже сохранена в другом сеансе")

// SetProfileFacetListener регистрирует обработчик изменений фильтров профиля.
func (s *Store) SetProfileFacetListener(listener func(profile string)) {
	s.onProfileFacetsChanged = listener
}

// PatchState сохраняет пользовательскую правку после проверки последней позиции.
func (s *Store) PatchState(ctx context.Context, id string, p StatePatch) (Record, error) {
	return s.withRecordAliases(s.patchState(ctx, id, p))
}

func (s *Store) patchState(ctx context.Context, id string, p StatePatch) (Record, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	current, err := s.getRecord(ctx, id)
	if err != nil {
		return Record{}, err
	}
	state := current.State
	if p.StateUpdatedAtBase != nil && *p.StateUpdatedAtBase != state.UpdatedAt {
		return Record{}, ErrPositionConflict
	}
	if p.StatusBase != nil && *p.StatusBase != state.Status {
		return Record{}, ErrPositionConflict
	}
	if p.PositionBase != nil {
		if p.Position == nil {
			return Record{}, errors.New("предыдущая позиция требует новой позиции")
		}
		if *p.PositionBase != state.Position {
			return Record{}, ErrPositionConflict
		}
	}
	if p.Favorite != nil {
		state.Favorite = *p.Favorite
	}
	if p.Rating != nil {
		if *p.Rating < 0 || *p.Rating > 5 {
			return Record{}, errors.New("оценка должна находиться между 0 и 5")
		}
		state.Rating = *p.Rating
	}
	if p.Status != nil {
		switch *p.Status {
		case "unread", "reading", "planned", "finished":
			state.Status = *p.Status
		default:
			return Record{}, errors.New("неизвестный статус чтения")
		}
	}
	if p.Position != nil {
		if p.Position.Ink != "" || p.Position.Fraction < 0 || p.Position.Fraction > 1 || p.Position.Chapter < 0 || p.Position.Block < 0 || p.Position.Page < 0 || p.Position.Offset < 0 {
			return Record{}, errors.New("неверная позиция чтения")
		}
		state.Position = *p.Position
	}
	if p.Status == nil && state.Status == "unread" && (p.StartReading || (p.Position != nil && p.PositionBase == nil)) {
		state.Status = "reading"
	}
	state.UpdatedAt = max(time.Now().UnixMilli(), state.UpdatedAt+1)
	position, _ := json.Marshal(state.Position)
	profile := ProfileID(ctx)
	_, err = s.db.ExecContext(ctx, `INSERT INTO reading_states(account_id,book_id,favorite,status,rating,position,fraction,updated_at) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(account_id,book_id) DO UPDATE SET favorite=excluded.favorite,status=excluded.status,rating=excluded.rating,position=excluded.position,fraction=excluded.fraction,updated_at=excluded.updated_at`, profile, id, state.Favorite, state.Status, state.Rating, string(position), state.Position.Fraction, state.UpdatedAt)
	if err != nil {
		return Record{}, err
	}
	if state.Status != current.State.Status && s.onProfileFacetsChanged != nil {
		s.onProfileFacetsChanged(profile)
	}
	current.State = state
	return current, nil
}

// AddAnnotation создаёт заметку, закладку либо выделение с координатами исходного ресурса.
func (s *Store) AddAnnotation(ctx context.Context, id string, a Annotation) (Annotation, error) {
	switch a.Kind {
	case "bookmark", "note", "highlight":
	default:
		return a, errors.New("тип записи: bookmark, note или highlight")
	}
	if len(a.Title) > 4096 || len(a.Text) > 1<<20 {
		return a, errors.New("заметка превышает допустимый размер")
	}
	if a.Position.Chapter < 0 || a.Position.Block < 0 || a.Position.Page < 0 || a.Position.Fraction < 0 || a.Position.Fraction > 1 {
		return a, errors.New("неверная позиция заметки")
	}
	r, err := s.Get(ctx, id)
	if err != nil {
		return a, err
	}
	if !validAnnotationGeometry(a, r.Format) {
		return a, errAnnotationGeometry
	}
	if a.ID == "" {
		a.ID = NewID()
	} else if _, err := hex.DecodeString(a.ID); len(a.ID) != 32 || err != nil || strings.ToLower(a.ID) != a.ID {
		return a, errors.New("некорректный идентификатор заметки")
	}
	a.BookID = id
	a.BookTitle = r.Metadata.Title
	a.BookAuthor = strings.Join(r.Metadata.Authors, ", ")
	a.BookFormat = r.Format
	a.CreatedAt = time.Now().UnixMilli()
	a.UpdatedAt = a.CreatedAt
	if a.Color == "" {
		a.Color = "blue"
	}
	a.Tags, err = NormalizeAnnotationTags(a.Tags)
	if err != nil {
		return a, err
	}
	review, err := annotationReview(a.Review)
	if err != nil {
		return a, err
	}
	tags, _ := json.Marshal(a.Tags)
	position, _ := json.Marshal(a.Position)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	result, err := s.db.ExecContext(ctx, `INSERT INTO annotations(id,account_id,book_id,kind,title,text,color,tags,position,created_at,updated_at,review) VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, a.ID, ProfileID(ctx), id, a.Kind, a.Title, a.Text, a.Color, string(tags), string(position), a.CreatedAt, a.UpdatedAt, review)
	if err != nil {
		return a, err
	}
	if n, err := result.RowsAffected(); n != 0 || err != nil {
		return a, err
	}
	return scanAnnotation(s.db.QueryRowContext(ctx, `SELECT `+annotationColumns+` FROM annotations a JOIN books b ON b.id=a.book_id WHERE a.id=? AND a.book_id=? AND a.account_id=?`, a.ID, id, ProfileID(ctx)))
}

// Annotations возвращает заметки с ограничением, пригодным для интерактивного поиска.
func (s *Store) Annotations(ctx context.Context, bookID, kind, q string) ([]Annotation, error) {
	return s.AnnotationsWithTag(ctx, bookID, kind, q, "", "")
}

// AnnotationsWithTag ограничивает поиск заметок указанным тегом и полкой.
func (s *Store) AnnotationsWithTag(ctx context.Context, bookID, kind, q, tag, collectionID string) ([]Annotation, error) {
	return s.findAnnotations(ctx, bookID, kind, q, tag, collectionID, false)
}

func (s *Store) ReviewCards(ctx context.Context, bookID, kind, q, tag, collectionID string) ([]Annotation, error) {
	return s.findAnnotations(ctx, bookID, kind, q, tag, collectionID, true)
}

func (s *Store) findAnnotations(ctx context.Context, bookID, kind, q, tag, collectionID string, cards bool) ([]Annotation, error) {
	columns := annotationColumns
	if cards && q == "" {
		columns = strings.Replace(columns, "a.text,a.color,a.tags,a.position", "'','',a.tags,'{}'", 1)
	}
	query := `SELECT ` + columns + ` FROM annotations a JOIN books b ON b.id=a.book_id WHERE a.account_id=?`
	args := []any{ProfileID(ctx)}
	if cards {
		query += ` AND a.review IS NOT NULL`
	}
	if bookID != "" {
		query += ` AND a.book_id=?`
		args = append(args, bookID)
	}
	if kind != "" {
		query += ` AND a.kind=?`
		args = append(args, kind)
	}
	scope, scopeArgs, err := s.collectionBookFilter(ctx, collectionID)
	if err != nil {
		return nil, err
	}
	query += scope
	if cards {
		query += ` ORDER BY json_extract(a.review,'$.due_at'),a.id`
	} else {
		query += ` ORDER BY a.updated_at DESC LIMIT 10000`
	}
	rows, err := s.db.QueryContext(ctx, query, append(args, scopeArgs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Annotation{}
	q = strings.ToLower(q)
	tag = strings.TrimSpace(tag)
	for rows.Next() {
		a, err := scanAnnotation(rows)
		if err != nil {
			return nil, err
		}
		matched := tag == ""
		for _, item := range a.Tags {
			matched = matched || strings.EqualFold(tag, item)
		}
		if matched && (q == "" || strings.Contains(strings.ToLower(a.Title+" "+a.Text+" "+a.BookTitle+" "+strings.Join(a.Tags, " ")), q)) {
			out = append(out, a)
			if cards && len(out) > 10000 {
				return nil, errors.New("слишком много карточек. Укажите тег или поисковый запрос")
			}
		}
	}
	return out, rows.Err()
}

// DeleteAnnotation удаляет только пользовательскую запись, не изменяя файл книги.
func (s *Store) DeleteAnnotation(ctx context.Context, id string) error {
	return s.DeleteAnnotationCompare(ctx, id, nil)
}

// DeleteAnnotationCompare допускает повтор удаления, сохраняя обновлённую на другом устройстве запись.
func (s *Store) DeleteAnnotationCompare(ctx context.Context, id string, base *int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM annotations WHERE id=? AND account_id=? AND (? IS NULL OR updated_at=?)`,
		id, ProfileID(ctx), base, base)
	if err != nil || base == nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 0 {
		return err
	}
	_, err = s.GetAnnotation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err == nil {
		err = ErrAnnotationConflict
	}
	return err
}

// Collections возвращает полки с числом явных участников.
func (s *Store) Collections(ctx context.Context) ([]Collection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id,c.name,c.description,c.query,count(cb.book_id),c.created_at FROM collections c LEFT JOIN collection_books cb ON cb.collection_id=c.id WHERE c.account_id=? GROUP BY c.id ORDER BY c.name`, ProfileID(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collection{}
	for rows.Next() {
		var c Collection
		if err = rows.Scan(&c.ID, &c.Name, &c.Description, &c.Query, &c.Count, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CollectionMembers возвращает ограниченный снимок связей полок текущего читателя.
func (s *Store) CollectionMembers(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT cb.collection_id,cb.book_id FROM collection_books cb JOIN collections c ON c.id=cb.collection_id
		WHERE c.account_id=? ORDER BY cb.collection_id,cb.book_id LIMIT 20000`, ProfileID(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := map[string][]string{}
	for rows.Next() {
		var id, bookID string
		if err := rows.Scan(&id, &bookID); err != nil {
			return nil, err
		}
		members[id] = append(members[id], bookID)
	}
	return members, rows.Err()
}

// SaveCollection создаёт или изменяет описание полки и сохранённый запрос.
func (s *Store) SaveCollection(ctx context.Context, c Collection) (Collection, error) {
	return s.SaveCollectionCompare(ctx, c, nil, false)
}

// ErrCollectionConflict сообщает об изменении описания полки на другом устройстве.
var ErrCollectionConflict = errors.New("коллекция изменилась на другом устройстве")

var ErrShelfDeleteStudyNotes = errors.New("на полке есть конспекты. Для удаления откройте полку в браузере")

// SaveCollectionCompare сверяет предыдущее описание полки перед сохранением правки.
func (s *Store) SaveCollectionCompare(ctx context.Context, c Collection, base *Collection, absent bool) (Collection, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return c, errors.New("название коллекции не может быть пустым")
	}
	if len(c.Name) > 512 {
		return c, errors.New("описание коллекции слишком длинное")
	}
	if err := ValidateCollectionQuery(c.Query); err != nil {
		return c, err
	}
	if c.ID == "" {
		c.ID = NewID()
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = time.Now().UnixMilli()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if c.Query != "" {
		var hasStudyNotes bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM study_notes n JOIN collections c ON c.id=n.collection_id WHERE c.id=? AND c.account_id=?)`, c.ID, ProfileID(ctx)).Scan(&hasStudyNotes); err != nil {
			return c, err
		}
		if hasStudyNotes {
			return c, errors.New("полку с конспектами нельзя превратить в умную подборку")
		}
	}
	if base != nil || absent {
		current, err := s.CollectionDetails(ctx, c.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c, err
		}
		if absent && err == nil || base != nil && (err != nil || !sameCollectionDetails(current, *base)) {
			return c, ErrCollectionConflict
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO collections(id,account_id,name,description,query,created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,description=excluded.description,query=excluded.query
		WHERE collections.account_id=excluded.account_id`, c.ID, ProfileID(ctx), c.Name, c.Description, c.Query, c.CreatedAt)
	if err != nil {
		return c, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return c, err
	} else if n == 0 {
		return c, sql.ErrNoRows
	}
	return c, nil
}

// DeleteCollection удаляет полку и её связи, сохраняя книги.
func (s *Store) DeleteCollection(ctx context.Context, id string) error {
	return s.deleteCollection(ctx, id, nil, false)
}

// DeleteCollectionCompare защищает отложенное удаление полки с конспектами.
func (s *Store) DeleteCollectionCompare(ctx context.Context, id string, base *Collection) error {
	return s.deleteCollection(ctx, id, base, true)
}

func (s *Store) deleteCollection(ctx context.Context, id string, base *Collection, deferred bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if deferred {
		var hasNotes bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM study_notes n JOIN collections c ON c.id=n.collection_id
			WHERE c.id=? AND c.account_id=?)`, id, ProfileID(ctx)).Scan(&hasNotes); err != nil {
			return err
		}
		if hasNotes {
			return ErrShelfDeleteStudyNotes
		}
	}
	if base != nil {
		current, err := s.CollectionDetails(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sameCollectionDetails(current, *base) {
			return ErrCollectionConflict
		}
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM collections WHERE id=? AND account_id=?`, id, ProfileID(ctx))
	return err
}

// CollectionDetails возвращает описание полки текущего профиля.
func (s *Store) CollectionDetails(ctx context.Context, id string) (Collection, error) {
	var current Collection
	err := s.db.QueryRowContext(ctx, `SELECT name,description,query FROM collections WHERE id=? AND account_id=?`, id, ProfileID(ctx)).Scan(&current.Name, &current.Description, &current.Query)
	return current, err
}

func sameCollectionDetails(a, b Collection) bool {
	return a.Name == b.Name && a.Description == b.Description && a.Query == b.Query
}

// AddToCollection добавляет выбранные ресурсы одной транзакцией.
func (s *Store) AddToCollection(ctx context.Context, id string, bookIDs []string) error {
	if len(bookIDs) > 10000 {
		return errors.New("слишком много книг в одном действии")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	profile := ProfileID(ctx)
	var existing string
	if err = tx.QueryRowContext(ctx, `SELECT id FROM collections WHERE id=? AND account_id=?`, id, profile).Scan(&existing); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO collection_books(collection_id,book_id)
		SELECT ?,b.id FROM books b WHERE b.id=? AND `+bookVisibility+` ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, bookID := range bookIDs {
		if _, err = stmt.ExecContext(ctx, id, bookID, profile); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RemoveFromCollection удаляет связь без удаления книги.
func (s *Store) RemoveFromCollection(ctx context.Context, id, bookID string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM collection_books WHERE collection_id=? AND book_id=? AND EXISTS(SELECT 1 FROM collections WHERE id=? AND account_id=?)`, id, bookID, id, ProfileID(ctx))
	return err
}
