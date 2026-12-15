package catalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"libreshelf/book"
	"libreshelf/source"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

// Store использует WAL: короткие записи не удерживают поток чтения интерфейса.
type Store struct {
	db                     *sql.DB
	writeMu                sync.Mutex
	comicSeriesAliasRules  func() map[string][]book.ComicSeriesAlias
	onProfileFacetsChanged func(profile string)
}

// Open открывает каталог и применяет идемпотентную начальную схему.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := registerComicQueries(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	u := sqliteFileURL(path)
	dsn := u.String() + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(6)
	if err = migrateInitial(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.ExecContext(ctx, schema+textSchema+bibliographySchema+metadataHistorySchema+copySizeIndex+profileSchema); err == nil {
		err = ensureINPXRevisions(ctx, db)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("схема каталога: %w", err)
	}
	if err = ensureGenres(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	if err = ensureBibliography(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	if err = ensureAnnotationFields(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func sqliteFileURL(path string) url.URL {
	dbPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(dbPath, "/") {
		dbPath = "/" + dbPath
	}
	return url.URL{Scheme: "file", Path: dbPath}
}

func migrateInitial(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > 1 {
		return fmt.Errorf("версия базы %d новее поддерживаемой версии 1", version)
	}
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='books'`).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(books)`)
	if err != nil {
		return err
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var def sql.NullString
		if err = rows.Scan(&cid, &name, &typ, &notNull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for name, definition := range map[string]string{"library_id": "TEXT NOT NULL DEFAULT ''", "metadata_source": "TEXT NOT NULL DEFAULT 'catalog'", "cover_source": "TEXT NOT NULL DEFAULT ''", "text_encoding": "TEXT NOT NULL DEFAULT ''"} {
		if !columns[name] {
			if _, err = db.ExecContext(ctx, `ALTER TABLE books ADD COLUMN `+name+` `+definition); err != nil {
				return err
			}
		}
	}
	return migrateProfileScope(ctx, db)
}

// Close завершает подключения после прекращения фоновых заданий.
func (s *Store) Close() error { return s.db.Close() }

// ID вычисляет устойчивый идентификатор наблюдения внутри источника.
func ID(sourceID, key string) string {
	h := sha256.Sum256([]byte(sourceID + "\x00" + key))
	return hex.EncodeToString(h[:16])
}

// NewID создаёт идентификатор пользовательской сущности без зависимости от базы данных.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

const schema = `
CREATE TABLE IF NOT EXISTS books(
 id TEXT NOT NULL UNIQUE, account_id TEXT NOT NULL DEFAULT '', source_id TEXT NOT NULL, source_key TEXT NOT NULL, library_id TEXT NOT NULL DEFAULT '',
 metadata TEXT NOT NULL, title TEXT NOT NULL, title_norm TEXT NOT NULL, author_text TEXT NOT NULL,
 author_norm TEXT NOT NULL, language TEXT NOT NULL, genres TEXT NOT NULL, series TEXT NOT NULL,
 description TEXT NOT NULL, format TEXT NOT NULL, text_encoding TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL, location TEXT NOT NULL,
 archive TEXT NOT NULL DEFAULT '', member TEXT NOT NULL DEFAULT '',
 availability TEXT NOT NULL, index_deleted INTEGER NOT NULL DEFAULT 0, index_present INTEGER NOT NULL DEFAULT 1,
 metadata_state TEXT NOT NULL DEFAULT 'basic', metadata_source TEXT NOT NULL DEFAULT 'catalog', cover_source TEXT NOT NULL DEFAULT '', source_sig TEXT NOT NULL, seen_generation INTEGER NOT NULL,
 added_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, cover_path TEXT NOT NULL DEFAULT '',cover_mime TEXT NOT NULL DEFAULT '',
 UNIQUE(source_id,source_key)
);
CREATE INDEX IF NOT EXISTS books_account ON books(account_id);
CREATE INDEX IF NOT EXISTS books_visible_count ON books(account_id,index_deleted,language);
CREATE INDEX IF NOT EXISTS books_facet_values ON books(account_id,language,format,source_id);
CREATE INDEX IF NOT EXISTS books_source ON books(source_id,seen_generation);
CREATE INDEX IF NOT EXISTS books_library_id ON books(source_id,library_id);
CREATE INDEX IF NOT EXISTS books_title ON books(title_norm,id);
CREATE INDEX IF NOT EXISTS books_card_added ON books(index_deleted,` + cardHasDetails + ` DESC,added_at DESC,id);
CREATE INDEX IF NOT EXISTS books_card_title ON books(index_deleted,` + cardHasDetails + ` DESC,title_norm,id);
CREATE INDEX IF NOT EXISTS books_card_author ON books(index_deleted,` + cardHasDetails + ` DESC,author_norm,title_norm,id);
CREATE INDEX IF NOT EXISTS books_card_language ON books(language,index_deleted,` + cardHasDetails + ` DESC,added_at DESC,id);
CREATE INDEX IF NOT EXISTS books_card_format ON books(format,index_deleted,` + cardHasDetails + ` DESC,added_at DESC,id);
CREATE INDEX IF NOT EXISTS books_card_source ON books(source_id,index_deleted,` + cardHasDetails + ` DESC,added_at DESC,id);
DROP INDEX IF EXISTS books_author;
DROP INDEX IF EXISTS books_added;
DROP INDEX IF EXISTS books_visible;
DROP INDEX IF EXISTS books_language_visible;
DROP INDEX IF EXISTS books_format_visible;
DROP INDEX IF EXISTS books_language;
DROP INDEX IF EXISTS books_format;
CREATE INDEX IF NOT EXISTS books_archive ON books(source_id,archive);
CREATE INDEX IF NOT EXISTS books_availability ON books(availability);
CREATE TABLE IF NOT EXISTS catalog_meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS book_genres(book_id TEXT NOT NULL REFERENCES books(id),genre TEXT NOT NULL,PRIMARY KEY(book_id,genre)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS genres_lookup ON book_genres(genre,book_id);
CREATE TRIGGER IF NOT EXISTS books_genres_ai AFTER INSERT ON books BEGIN
 INSERT OR IGNORE INTO book_genres(book_id,genre) SELECT new.id,value FROM json_each(new.genres) WHERE value<>'';
END;
CREATE TRIGGER IF NOT EXISTS books_genres_au AFTER UPDATE OF genres ON books WHEN old.genres!=new.genres BEGIN
 DELETE FROM book_genres WHERE book_id=old.id;
 INSERT OR IGNORE INTO book_genres(book_id,genre) SELECT new.id,value FROM json_each(new.genres) WHERE value<>'';
END;
CREATE VIRTUAL TABLE IF NOT EXISTS books_fts USING fts5(title,author_text,series,description,content='books',content_rowid='rowid',tokenize='unicode61 remove_diacritics 2',prefix='2 3');
CREATE TRIGGER IF NOT EXISTS books_ai AFTER INSERT ON books BEGIN
 INSERT INTO books_fts(rowid,title,author_text,series,description) VALUES(new.rowid,new.title,new.author_text,new.series,new.description);
END;
CREATE TRIGGER IF NOT EXISTS books_au AFTER UPDATE OF title,author_text,series,description ON books
WHEN old.title!=new.title OR old.author_text!=new.author_text OR old.series!=new.series OR old.description!=new.description BEGIN
 INSERT INTO books_fts(books_fts,rowid,title,author_text,series,description) VALUES('delete',old.rowid,old.title,old.author_text,old.series,old.description);
 INSERT INTO books_fts(rowid,title,author_text,series,description) VALUES(new.rowid,new.title,new.author_text,new.series,new.description);
END;
` + readingStateSchema + `
CREATE INDEX IF NOT EXISTS reading_status ON reading_states(account_id,status);
CREATE INDEX IF NOT EXISTS reading_favorite ON reading_states(account_id,favorite,book_id);
CREATE TABLE IF NOT EXISTS hidden_copies(account_id TEXT NOT NULL,book_id TEXT NOT NULL REFERENCES books(id) ON DELETE CASCADE,PRIMARY KEY(account_id,book_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS annotations(id TEXT PRIMARY KEY,account_id TEXT NOT NULL DEFAULT '',book_id TEXT NOT NULL REFERENCES books(id),kind TEXT NOT NULL,title TEXT NOT NULL,text TEXT NOT NULL,color TEXT NOT NULL,tags TEXT NOT NULL DEFAULT '[]',review TEXT,position TEXT NOT NULL,created_at INTEGER NOT NULL,updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS annotations_account ON annotations(account_id,updated_at DESC);
CREATE INDEX IF NOT EXISTS annotations_book ON annotations(book_id,created_at);
CREATE TABLE IF NOT EXISTS collections(id TEXT PRIMARY KEY,account_id TEXT NOT NULL DEFAULT '',name TEXT NOT NULL,description TEXT NOT NULL,query TEXT NOT NULL DEFAULT '',created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS collection_books(collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,book_id TEXT NOT NULL REFERENCES books(id),PRIMARY KEY(collection_id,book_id));
CREATE TABLE IF NOT EXISTS study_notes(id TEXT PRIMARY KEY,collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,title TEXT NOT NULL,body TEXT NOT NULL,citations TEXT NOT NULL,revision INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS study_notes_collection ON study_notes(collection_id,id);
CREATE TABLE IF NOT EXISTS study_note_receipts(note_id TEXT PRIMARY KEY REFERENCES study_notes(id) ON DELETE CASCADE,operation_id TEXT NOT NULL,request_hash TEXT NOT NULL,revision INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS study_note_receipt_history(
 note_id TEXT NOT NULL REFERENCES study_notes(id) ON DELETE CASCADE,revision INTEGER NOT NULL,
 operation_id TEXT NOT NULL,request_hash TEXT NOT NULL,citation_count INTEGER NOT NULL,
 PRIMARY KEY(note_id,revision)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS source_runs(source_id TEXT PRIMARY KEY,generation INTEGER NOT NULL,completed INTEGER NOT NULL DEFAULT 0,updated_at INTEGER NOT NULL);
PRAGMA user_version=1;
`

// BeginScan выделяет новое поколение; незавершённое поколение не удаляет прежние записи.
func (s *Store) BeginScan(ctx context.Context, sourceID string) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.beginScan(ctx, sourceID)
}

func (s *Store) beginScan(ctx context.Context, sourceID string) (int64, error) {
	gen := time.Now().UnixNano()
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_runs(source_id,generation,completed,updated_at) VALUES(?,?,0,?) ON CONFLICT(source_id) DO UPDATE SET generation=excluded.generation,completed=0,updated_at=excluded.updated_at`, sourceID, gen, time.Now().UnixMilli())
	return gen, err
}

// UpsertBatch сохраняет ограниченную группу наблюдений одной транзакцией.
func (s *Store) UpsertBatch(ctx context.Context, entries []source.Entry, generation int64) error {
	return s.upsertBatch(ctx, entries, generation, nil)
}

func (s *Store) upsertBatch(ctx context.Context, entries []source.Entry, generation int64, checkpoint *scanCheckpoint) error {
	if len(entries) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if _, err := conn.ExecContext(context.Background(), `PRAGMA temp_store=DEFAULT`); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		_ = conn.Close()
	}()
	// Журнал отката отдельного UPSERT остаётся в памяти только на время записи порции.
	if _, err = conn.ExecContext(ctx, `PRAGMA temp_store=MEMORY`); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const maxRowsPerStatement = 64
	rowsPerStatement := min(maxRowsPerStatement, len(entries))
	stmt, err := tx.PrepareContext(ctx, bookUpsertSQL(rowsPerStatement))
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().UnixMilli()
	args := make([]any, 0, rowsPerStatement*25)
	for i, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.SourceID == "" || e.Key == "" {
			return errors.New("источник не указал идентичность записи")
		}
		m := e.Metadata
		if m.Authors == nil {
			m.Authors = []string{}
		}
		if m.Genres == nil {
			m.Genres = []string{}
		}
		if m.Title == "" {
			m.Title = filepath.Base(e.Location.Member)
			if m.Title == "." || m.Title == "" {
				m.Title = filepath.Base(e.Location.Path)
			}
		}
		if m.Language == "" {
			m.Language = "und"
		}
		mb, _ := json.Marshal(m)
		gb, _ := json.Marshal(m.Genres)
		lb, _ := json.Marshal(e.Location)
		eb, _ := json.Marshal(e)
		sig := sha256.Sum256(eb)
		availability := e.Availability
		if availability == "" {
			availability = "unknown"
		}
		authors := strings.Join(m.Authors, ", ")
		args = append(args, ID(e.SourceID, e.Key), ProfileID(ctx), e.SourceID, e.Key, e.LibraryID, string(mb), m.Title, strings.ToLower(m.Title), authors, strings.ToLower(authors), m.Language, string(gb), m.Series, m.Description, strings.ToLower(e.Format), e.Size, string(lb), e.Location.Archive, e.Location.Member, availability, e.IndexDeleted, hex.EncodeToString(sig[:]), generation, now, now)
		rows := i%rowsPerStatement + 1
		if rows == rowsPerStatement {
			_, err = stmt.ExecContext(ctx, args...)
		} else if i == len(entries)-1 {
			_, err = tx.ExecContext(ctx, bookUpsertSQL(rows), args...)
		} else {
			continue
		}
		if err != nil {
			return err
		}
		args = args[:0]
	}
	if checkpoint != nil {
		if err := writeScanCheckpoint(ctx, tx, entries[0].SourceID, *checkpoint); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func bookUpsertSQL(rows int) string {
	return strings.Replace(upsertSQL, upsertRowValues, upsertRowValues+strings.Repeat(","+upsertRowValues, rows-1), 1)
}

const upsertRowValues = `(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`

const useScannedMetadata = "books.metadata_state IN ('basic','failed') AND books.metadata_source<>'" + MetadataOriginINPX + "'"

// Повторяем чтение недостающих деталей только после изменения записи ZIP.
const recheckINPXFB2 = `books.metadata_state='enriched' AND books.metadata_source='` + MetadataOriginINPX + `'
 AND excluded.format='fb2' AND excluded.source_key GLOB 'zip:*'
 AND books.source_sig<>excluded.source_sig AND (books.description='' OR books.cover_source='')`

const comicHasIssue = `COALESCE(json_extract(books.metadata,'$.series_number'),'')<>'' OR COALESCE(json_extract(books.metadata,'$.series_index'),0)<>0`
const backfillComicSeries = `books.metadata_state='enriched' AND books.metadata_source IN ('catalog','embedded')
 AND books.format=excluded.format AND excluded.format IN ('cbr','cbz') AND excluded.series<>''
 AND (excluded.source_key LIKE 'file:%' OR excluded.source_key LIKE 'zip:%')
 AND (books.series='' OR (NOT (` + comicHasIssue + `) AND COALESCE(json_extract(excluded.metadata,'$.series_number'),'')<>'')
   OR (COALESCE(json_extract(books.metadata,'$.series_volume'),'')='' AND json_extract(excluded.metadata,'$.series_volume') IS NOT NULL))`

const comicSeries = `COALESCE(NULLIF(books.series,''),excluded.series)`
const withScannedComicSeries = `json_patch(books.metadata,json_object(
 'series',` + comicSeries + `,
 'series_volume',COALESCE(NULLIF(json_extract(books.metadata,'$.series_volume'),''),json_extract(excluded.metadata,'$.series_volume')),
 'series_number',CASE WHEN ` + comicHasIssue + ` THEN json_extract(books.metadata,'$.series_number') ELSE json_extract(excluded.metadata,'$.series_number') END,
 'series_index',CASE WHEN ` + comicHasIssue + ` THEN json_extract(books.metadata,'$.series_index') ELSE json_extract(excluded.metadata,'$.series_index') END))`

const upsertSQL = `INSERT INTO books(id,account_id,source_id,source_key,library_id,metadata,title,title_norm,author_text,author_norm,language,genres,series,description,format,size,location,archive,member,availability,index_deleted,source_sig,seen_generation,added_at,updated_at)
 VALUES` + upsertRowValues + `
 ON CONFLICT(id) DO UPDATE SET
 metadata_state=CASE WHEN books.metadata_state='failed' OR (` + recheckINPXFB2 + `) THEN 'basic' ELSE books.metadata_state END,library_id=excluded.library_id,
 metadata=CASE WHEN ` + useScannedMetadata + ` THEN excluded.metadata WHEN ` + backfillComicSeries + ` THEN ` + withScannedComicSeries + ` ELSE books.metadata END,
 title=CASE WHEN ` + useScannedMetadata + ` THEN excluded.title ELSE books.title END,
 title_norm=CASE WHEN ` + useScannedMetadata + ` THEN excluded.title_norm ELSE books.title_norm END,
 author_text=CASE WHEN ` + useScannedMetadata + ` THEN excluded.author_text ELSE books.author_text END,
 author_norm=CASE WHEN ` + useScannedMetadata + ` THEN excluded.author_norm ELSE books.author_norm END,
 language=CASE WHEN ` + useScannedMetadata + ` THEN excluded.language ELSE books.language END,
 genres=CASE WHEN ` + useScannedMetadata + ` THEN excluded.genres ELSE books.genres END,
 series=CASE WHEN ` + useScannedMetadata + ` THEN excluded.series WHEN ` + backfillComicSeries + ` THEN ` + comicSeries + ` ELSE books.series END,
 description=CASE WHEN ` + useScannedMetadata + ` THEN excluded.description ELSE books.description END,
 format=excluded.format,size=excluded.size,location=excluded.location,archive=excluded.archive,member=excluded.member,
 availability=CASE WHEN excluded.availability='unknown' AND books.location=excluded.location THEN books.availability ELSE excluded.availability END,
 index_deleted=excluded.index_deleted,index_present=1,source_sig=excluded.source_sig,seen_generation=excluded.seen_generation,
 updated_at=CASE WHEN ` + backfillComicSeries + ` THEN MAX(books.updated_at+1,excluded.updated_at)
   WHEN books.source_sig!=excluded.source_sig THEN MAX(books.updated_at+1,excluded.updated_at) ELSE books.updated_at END`

// CompleteScan отмечает отсутствие в индексе только после успешного полного обхода.
func (s *Store) CompleteScan(ctx context.Context, sourceID string, generation int64, complete bool) error {
	return s.completeScan(ctx, sourceID, generation, complete, nil)
}

// CompleteFilesScan дополнительно подтверждает отсутствие файлов в пределах завершённого обхода.
func (s *Store) CompleteFilesScan(ctx context.Context, def source.Definition, generation int64, formats []string) error {
	root, err := filepath.Abs(def.Path)
	if err != nil {
		return err
	}
	separator := string(filepath.Separator)
	prefix := strings.TrimSuffix(root, separator) + separator
	selectedFormats, err := json.Marshal(formats)
	if err != nil {
		return err
	}
	return s.completeScan(ctx, def.ID, generation, true, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `WITH unseen(id,path) AS (
			SELECT id,COALESCE(NULLIF(archive,''),json_extract(location,'$.path')) FROM books
			WHERE source_id=@source AND seen_generation<>@generation AND availability<>'missing'
			AND format IN (SELECT value FROM json_each(@formats))
		)
		UPDATE books SET availability='missing' WHERE id IN (
			SELECT id FROM unseen WHERE path=@root OR
			(substr(path,1,length(@prefix))=@prefix AND
			 (@recursive OR instr(substr(path,length(@prefix)+1),@separator)=0))
		)`, sql.Named("source", def.ID), sql.Named("generation", generation), sql.Named("formats", string(selectedFormats)),
			sql.Named("root", root), sql.Named("prefix", prefix), sql.Named("recursive", def.Recursive), sql.Named("separator", separator))
		return err
	})
}

func (s *Store) completeScan(ctx context.Context, sourceID string, generation int64, complete bool, reconcile func(*sql.Tx) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if complete {
		if _, err = tx.ExecContext(ctx, `UPDATE books SET index_present=0 WHERE source_id=? AND seen_generation<>? AND index_present=1`, sourceID, generation); err != nil {
			return err
		}
	}
	if reconcile != nil {
		if err = reconcile(tx); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE source_runs SET completed=1,updated_at=? WHERE source_id=? AND generation=?`, time.Now().UnixMilli(), sourceID, generation); err != nil {
		return err
	}
	return tx.Commit()
}

// SetMetadata сохраняет обогащённые либо вручную закреплённые сведения.
func (s *Store) SetMetadata(ctx context.Context, id string, m book.Metadata, manual bool) error {
	if manual {
		_, err := s.TrackDetails(ctx, id, func(Record) DetailsChange {
			return DetailsChange{Metadata: &m, MetadataSource: "manual", Manual: true}
		})
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeMetadata(ctx, s.db, id, m, false, "embedded")
}

// CoverChange связывает опубликованное изображение с его типом и происхождением.
type CoverChange struct {
	Path, MIME, Source string
}

// DetailsChange объединяет поля и обложку для единой фиксации каталога.
type DetailsChange struct {
	Metadata       *book.Metadata
	MetadataSource string
	Manual         bool
	Cover          *CoverChange
}

// ChangeDetails вычисляет правку по актуальной записи под блокировкой записи и возвращает прежнее состояние.
// Функция prepare выполняет только вычисления над переданной записью.
func (s *Store) ChangeDetails(ctx context.Context, id string, prepare func(Record) DetailsChange) (Record, error) {
	previous, _, err := s.changeDetails(ctx, id, prepare, false)
	return previous, err
}

// TrackDetails фиксирует явную правку и запись журнала в общей транзакции.
// Возвращаются пути обложек, ссылки на которые больше не удерживаются журналом или каталогом.
func (s *Store) TrackDetails(ctx context.Context, id string, prepare func(Record) DetailsChange) ([]string, error) {
	_, expired, err := s.changeDetails(ctx, id, prepare, true)
	return expired, err
}

func (s *Store) changeDetails(ctx context.Context, id string, prepare func(Record) DetailsChange, tracked bool) (Record, []string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Record{}, nil, err
	}
	defer tx.Rollback()
	previous, err := scanRecord(tx.QueryRowContext(ctx, getRecordSQL, ProfileID(ctx), id, ProfileID(ctx)))
	if err != nil {
		return previous, nil, err
	}
	change := prepare(previous)
	if change.Metadata != nil {
		if err = writeMetadata(ctx, tx, id, *change.Metadata, change.Manual, change.MetadataSource); err != nil {
			return previous, nil, err
		}
	}
	if change.Cover != nil {
		cover := change.Cover
		if _, err = tx.ExecContext(ctx, `UPDATE books SET cover_path=?,cover_mime=?,cover_source=?,updated_at=MAX(updated_at+1,?) WHERE id=?`, cover.Path, cover.MIME, cover.Source, time.Now().UnixMilli(), id); err != nil {
			return previous, nil, err
		}
	}
	var expired []string
	if tracked && (change.Metadata != nil || change.Cover != nil) {
		current, err := scanRecord(tx.QueryRowContext(ctx, getRecordSQL, ProfileID(ctx), id, ProfileID(ctx)))
		if err != nil {
			return previous, nil, err
		}
		expired, err = recordMetadataRevision(ctx, tx, previous, current)
		if err != nil {
			return previous, nil, err
		}
	}
	return previous, expired, tx.Commit()
}

// ApplyObservedDetails сохраняет результат фоновой работы, пока исходные сведения не изменились.
func (s *Store) ApplyObservedDetails(ctx context.Context, observed Record, change DetailsChange) error {
	_, err := s.ChangeDetails(ctx, observed.ID, func(current Record) DetailsChange {
		if current.UpdatedAt != observed.UpdatedAt || current.Location != observed.Location || current.TextEncoding != observed.TextEncoding ||
			current.IndexPresent != observed.IndexPresent || current.IndexDeleted != observed.IndexDeleted || current.Availability != observed.Availability ||
			current.MetadataState != observed.MetadataState || current.MetadataSource != observed.MetadataSource ||
			current.CoverPath != observed.CoverPath || current.CoverMIME != observed.CoverMIME || current.CoverSource != observed.CoverSource ||
			!reflect.DeepEqual(current.Metadata, observed.Metadata) {
			return DetailsChange{}
		}
		return change
	})
	return err
}

func writeMetadata(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id string, m book.Metadata, manual bool, origin string) error {
	state := "enriched"
	if manual {
		state = "manual"
	}
	return writeMetadataState(ctx, db, id, m, state, origin)
}

func writeMetadataState(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id string, m book.Metadata, state, origin string) error {
	if strings.TrimSpace(m.Title) == "" {
		return errors.New("название не может быть пустым")
	}
	if m.Authors == nil {
		m.Authors = []string{}
	}
	if m.Genres == nil {
		m.Genres = []string{}
	}
	if m.Language == "" {
		m.Language = "und"
	}
	mb, err := json.Marshal(m)
	if err != nil {
		return err
	}
	gb, _ := json.Marshal(m.Genres)
	authors := strings.Join(m.Authors, ", ")
	_, err = db.ExecContext(ctx, `UPDATE books SET metadata=?,title=?,title_norm=?,author_text=?,author_norm=?,language=?,genres=?,series=?,description=?,metadata_state=?,metadata_source=?,updated_at=? WHERE id=? AND (? OR metadata_state<>'manual')`, string(mb), m.Title, strings.ToLower(m.Title), authors, strings.ToLower(authors), m.Language, string(gb), m.Series, m.Description, state, origin, time.Now().UnixMilli(), id, state == "manual")
	return err
}

// SetCover сохраняет ссылку на кэш, не помещая изображение в основной индекс.
func (s *Store) SetCover(ctx context.Context, id, path, mime string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE books SET cover_path=?,cover_mime=?,cover_source='embedded' WHERE id=? AND cover_source IN ('','embedded')`, path, mime, id)
	return err
}

// SetCoverSource сохраняет происхождение внешней обложки и защищает её от фоновой замены.
func (s *Store) SetCoverSource(ctx context.Context, id, path, mime, origin string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE books SET cover_path=?,cover_mime=?,cover_source=? WHERE id=?`, path, mime, origin, id)
	return err
}

// SetMetadataSource фиксирует источник последнего принятого обогащения.
func (s *Store) SetMetadataSource(ctx context.Context, id, origin string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE books SET metadata_source=? WHERE id=?`, origin, id)
	return err
}

// MarkMetadataFailed прекращает автоматические повторы повреждённого файла до явного обновления.
func (s *Store) MarkMetadataFailed(ctx context.Context, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE books SET metadata_state='failed',updated_at=? WHERE id=? AND metadata_state='basic'`, time.Now().UnixMilli(), id)
	return err
}

// SetAvailability изменяет наблюдаемое наличие, не затрагивая пометку INPX.
func (s *Store) SetAvailability(ctx context.Context, id, value string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE books SET availability=? WHERE id=?`, value, id)
	return err
}

// Archive перечисляет один архив источника без загрузки всех книг в память.
type Archive struct {
	Path  string
	Count int64
}

// Archives возвращает только имена контейнеров для последовательной проверки каталогов ZIP.
func (s *Store) Archives(ctx context.Context, sourceID string) ([]Archive, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT archive,count(*) FROM books WHERE source_id=? AND archive<>'' GROUP BY archive ORDER BY archive`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Archive
	for rows.Next() {
		var a Archive
		if err = rows.Scan(&a.Path, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CheckArchive применяет результат единственного чтения центрального каталога ZIP.
func (s *Store) CheckArchive(ctx context.Context, sourceID, path, unavailable string, members map[string]bool) error {
	return s.CheckArchiveVersion(ctx, sourceID, path, unavailable, members, "")
}

// CheckArchiveVersion согласует доступность книг и состояние извлечённых сведений за одну фиксацию.
func (s *Store) CheckArchiveVersion(ctx context.Context, sourceID, path, unavailable string, members map[string]bool, version string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var archiveChanged bool
	if unavailable == "" && version != "" {
		// Старый маркер недоступности требует одной проверки: прежняя версия неизвестна.
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM text_archive_versions WHERE source_id=? AND path=? AND version<>?
		)`, sourceID, path, version).Scan(&archiveChanged)
		if err != nil {
			return err
		}
		if err = recordArchiveTextVersion(ctx, tx, sourceID, path, version); err != nil {
			return err
		}
	}
	if unavailable != "" {
		_, err = tx.ExecContext(ctx, `UPDATE books SET availability=? WHERE source_id=? AND archive=?`, unavailable, sourceID, path)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,member FROM books WHERE source_id=? AND archive=?`, sourceID, path)
	if err != nil {
		return err
	}
	type pair struct{ id, member string }
	batch := make([]pair, 0, 4096)
	for rows.Next() {
		var p pair
		if err = rows.Scan(&p.id, &p.member); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `UPDATE books SET availability=? WHERE id=? AND availability<>?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range batch {
		state := "missing"
		if members[p.member] {
			state = "present"
		}
		if _, err = stmt.ExecContext(ctx, state, p.id, state); err != nil {
			return err
		}
	}
	if archiveChanged {
		// Проверка INPX знает версию всего ZIP. Недостающие сведения прочитает очередь при просмотре книги.
		_, err = tx.ExecContext(ctx, `UPDATE books INDEXED BY books_archive SET metadata_state='basic',updated_at=MAX(updated_at+1,?)
			WHERE source_id=? AND archive=? AND availability='present' AND index_present=1 AND index_deleted=0
			AND format='fb2' AND metadata_state IN ('basic','enriched') AND metadata_source IN ('catalog','embedded','`+MetadataOriginINPX+`')
			AND (description='' OR cover_source='')`, time.Now().UnixMilli(), sourceID, path)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func ensureGenres(ctx context.Context, db *sql.DB) error {
	var exists int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM catalog_meta WHERE key='genres-v1'`).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO book_genres(book_id,genre) SELECT b.id,g.value FROM books b,json_each(b.genres) g WHERE g.value<>''`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_meta(key,value) VALUES('genres-v1','1')`); err != nil {
		return err
	}
	return tx.Commit()
}
