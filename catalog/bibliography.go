package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"libreshelf/book"
)

const bibliographySchema = `
CREATE TABLE IF NOT EXISTS bibliography_authors(id INTEGER PRIMARY KEY,name TEXT NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS book_author_memberships(
 book_id TEXT NOT NULL REFERENCES books(id),author_id INTEGER NOT NULL REFERENCES bibliography_authors(id),
 PRIMARY KEY(book_id,author_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS book_author_lookup ON book_author_memberships(author_id,book_id);
CREATE VIRTUAL TABLE IF NOT EXISTS bibliography_authors_fts USING fts5(name,content='bibliography_authors',content_rowid='id',tokenize='unicode61 remove_diacritics 2',prefix='2 3');
CREATE TRIGGER IF NOT EXISTS bibliography_authors_ai AFTER INSERT ON bibliography_authors BEGIN
 INSERT INTO bibliography_authors_fts(rowid,name) VALUES(new.id,new.name);
END;
CREATE TRIGGER IF NOT EXISTS books_authors_ai AFTER INSERT ON books BEGIN
 INSERT OR IGNORE INTO bibliography_authors(name) SELECT value FROM json_each(new.metadata,'$.authors') WHERE trim(value)<>'';
 INSERT OR IGNORE INTO book_author_memberships(book_id,author_id)
 SELECT new.id,a.id FROM json_each(new.metadata,'$.authors') j JOIN bibliography_authors a ON a.name=j.value;
END;
CREATE TRIGGER IF NOT EXISTS books_authors_au AFTER UPDATE OF metadata ON books
WHEN json_extract(old.metadata,'$.authors') IS NOT json_extract(new.metadata,'$.authors') BEGIN
 DELETE FROM book_author_memberships WHERE book_id=old.id;
 INSERT OR IGNORE INTO bibliography_authors(name) SELECT value FROM json_each(new.metadata,'$.authors') WHERE trim(value)<>'';
 INSERT OR IGNORE INTO book_author_memberships(book_id,author_id)
 SELECT new.id,a.id FROM json_each(new.metadata,'$.authors') j JOIN bibliography_authors a ON a.name=j.value;
END;
CREATE INDEX IF NOT EXISTS books_series_lookup ON books(series,language,COALESCE(json_extract(metadata,'$.authors[0]'),'') ) WHERE series<>'';
CREATE INDEX IF NOT EXISTS books_comic_issues ON books(format,series) WHERE format IN ('cbr','cbz');
CREATE INDEX IF NOT EXISTS books_comic_repair_seek ON books(source_id,source_key)
 WHERE format IN ('cbr','cbz');
CREATE INDEX IF NOT EXISTS books_comic_alias_lookup ON books(comic_series_name(CAST(series AS TEXT)),source_id) WHERE format IN ('cbr','cbz');
`

func ensureBibliography(ctx context.Context, db *sql.DB) error {
	var ready bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_meta WHERE key='bibliography-v1')`).Scan(&ready); err != nil || ready {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO bibliography_authors(name)
		SELECT DISTINCT j.value FROM books b,json_each(b.metadata,'$.authors') j WHERE trim(j.value)<>'';
		INSERT OR IGNORE INTO book_author_memberships(book_id,author_id)
		SELECT b.id,a.id FROM books b,json_each(b.metadata,'$.authors') j JOIN bibliography_authors a ON a.name=j.value;
		INSERT INTO catalog_meta(key,value) VALUES('bibliography-v1','1');`); err != nil {
		return err
	}
	return tx.Commit()
}

// AuthorEntry показывает точное библиографическое имя и число подходящих книг.
type AuthorEntry struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// SeriesEntry описывает отдельную группу каталога серий.
type SeriesEntry struct {
	Name      string `json:"name"`
	Author    string `json:"author"`
	Language  string `json:"language"`
	Group     string `json:"series_group"`
	Volume    string `json:"volume,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Example   string `json:"example_title,omitempty"`
	Count     int64  `json:"count"`
}

func leadAuthor(alias string) string {
	return `COALESCE(json_extract(` + alias + `.metadata,'$.authors[0]'),'')`
}

func seriesVolumeNumber(alias string) string {
	return `max(0,COALESCE(json_extract(` + alias + `.metadata,'$.series_index'),0))`
}

func seriesPosition(alias string) string {
	number := seriesVolumeNumber(alias)
	return number + `=0,` + number + `,` + alias + `.title_norm,` + alias + `.id`
}

// Условия видимости, источники и скрытые копии всегда задаёт scopedWhere.
// Персональное состояние нужно только для фильтров чтения и правил полок.
func bibliographyState(ctx context.Context, q Query, args []any) (string, []any) {
	if q.Status == "" && q.Favorite == nil && q.Rules == nil {
		return "", args
	}
	return readingJoin, append([]any{ProfileID(ctx)}, args...)
}

// Authors выполняет поиск по именам авторов и ограничивает выдачу страницей.
func (s *Store) Authors(ctx context.Context, q Query) (Page[AuthorEntry], error) {
	name := q.Q
	q.Q = ""
	where, args, err := scopedWhere(ctx, q)
	if err != nil {
		return Page[AuthorEntry]{}, err
	}
	if strings.TrimSpace(name) != "" {
		if terms := searchTerms(name); terms != "" {
			where += ` AND a.id IN (SELECT rowid FROM bibliography_authors_fts WHERE bibliography_authors_fts MATCH ?)`
			args = append(args, terms)
		} else {
			where += ` AND 0=1`
		}
	}
	// Обход начинается с подходящих имён, поскольку обратный порядок проверяет каждое имя для каждой книги.
	join, args := bibliographyState(ctx, q, args)
	grouped := `SELECT a.name,count(*) FROM bibliography_authors a
		CROSS JOIN book_author_memberships m ON m.author_id=a.id CROSS JOIN books b ON b.id=m.book_id
		` + join + where + ` GROUP BY a.name`
	return bibliographyPage(ctx, s.db, q, grouped, `name COLLATE NOCASE,name`, args, func(rows *sql.Rows, total *int64) (AuthorEntry, error) {
		var item AuthorEntry
		err := rows.Scan(&item.Name, &item.Count, total)
		return item, err
	})
}

// Series возвращает книжные серии и отдельные тома комиксов.
func (s *Store) Series(ctx context.Context, q Query) (Page[SeriesEntry], error) {
	name := q.Q
	q.Q = ""
	from := ` FROM books b `
	where, args, err := scopedWhere(ctx, q)
	if err != nil {
		return Page[SeriesEntry]{}, err
	}
	if strings.TrimSpace(name) != "" {
		if terms := searchTerms(name); terms != "" {
			aliases := confirmedComicMatches(s.comicAliasRules(), book.ComicSeriesNameKey(name), false)
			if len(aliases) > 0 {
				from = strings.Replace(from, "FROM books b ", "FROM books b NOT INDEXED ", 1)
			}
			rows, values := appendComicAliasRows(`SELECT rowid FROM books_fts WHERE books_fts MATCH ?`, []any{`series : (` + terms + `)`}, aliases, "")
			where += ` AND b.rowid IN (` + rows + `)`
			args = append(args, values...)
		} else {
			where += ` AND 0=1`
		}
	}
	comic := comicFormats("b")
	join, args := bibliographyState(ctx, q, args)
	grouped := `SELECT b.series AS name,CASE WHEN ` + comic + ` THEN '' ELSE ` + leadAuthor("b") + ` END AS author,b.language,
		CASE WHEN ` + comic + ` THEN ` + comicGroup("b") + ` ELSE '` + booksSeriesGroup + `' END AS series_group,
		CASE WHEN ` + comic + ` THEN COALESCE(json_extract(b.metadata,'$.series_volume'),'') ELSE '' END AS volume,
		CASE WHEN ` + comic + ` THEN COALESCE(json_extract(b.metadata,'$.publisher'),'') ELSE '' END AS publisher,
		CASE WHEN ` + comic + ` THEN min(b.title) ELSE '' END,count(*)` + from + join + where +
		` AND b.series<>'' GROUP BY b.series,author,b.language,series_group,volume,publisher`
	return bibliographyPage(ctx, s.db, q, grouped, `name COLLATE NOCASE,name,author COLLATE NOCASE,author,language,volume='',CAST(volume AS INTEGER),publisher,series_group`, args, func(rows *sql.Rows, total *int64) (SeriesEntry, error) {
		var item SeriesEntry
		err := rows.Scan(&item.Name, &item.Author, &item.Language, &item.Group, &item.Volume, &item.Publisher, &item.Example, &item.Count, total)
		return item, err
	})
}

func bibliographyPage[T any](ctx context.Context, db *sql.DB, q Query, grouped, order string, args []any, item func(*sql.Rows, *int64) (T, error)) (Page[T], error) {
	if q.Limit <= 0 {
		q.Limit = 60
	}
	out := Page[T]{Items: []T{}, Limit: min(q.Limit, 200), Offset: max(0, q.Offset)}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Считаем группы по уже отобранным строкам до применения LIMIT.
	// Повторная агрегация нужна лишь для запроса за последней страницей.
	query := `SELECT *,count(*) OVER () FROM (` + grouped + `) ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	rows, err := tx.QueryContext(ctx, query, append(args, out.Limit, out.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		value, err := item(rows, &out.Total)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, value)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.Offset > 0 && len(out.Items) == 0 {
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM (`+grouped+`)`, args...).Scan(&out.Total)
	}
	return out, err
}

// NextInSeries ищет следующий экземпляр в том же библиографическом ряду.
func (s *Store) NextInSeries(ctx context.Context, id string) (*Record, error) {
	origin, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if origin.Metadata.Series == "" {
		return nil, nil
	}
	order := seriesPosition("b")
	scope := `b.language=origin.language AND ` + leadAuthor("b") + `=` + leadAuthor("origin")
	number := seriesVolumeNumber("b")
	args := []any{ProfileID(ctx), id}
	var after any = origin.Metadata.SeriesIndex
	if origin.SeriesGroup != "" {
		key := book.ComicIssueKey(origin.Metadata.SeriesNumber, origin.Metadata.SeriesIndex)
		if key == "" {
			return nil, nil
		}
		order, number, after = comicPosition("b"), comicIssue("b"), key
		scope = comicFormats("b") + ` AND ` + comicGroup("b") + `=?`
		args = append(args, origin.SeriesGroup)
	} else if origin.Metadata.SeriesIndex <= 0 {
		return nil, nil
	} else {
		scope += ` AND NOT (` + comicFormats("b") + `)`
	}
	query := `SELECT ` + recordColumns + recordFrom + `JOIN books origin ON origin.id=?
		WHERE b.series<>'' AND b.series=origin.series AND ` + scope + `
		AND ` + bookVisibility + ` AND b.index_deleted=0 AND b.index_present=1 AND b.availability IN ('present','unknown')
		AND ` + number + `>?`
	query, args = restrictHiddenCopies(ctx, query, append(args, ProfileID(ctx), after), false)
	value, err := scanRecord(s.db.QueryRowContext(ctx, query+` ORDER BY `+order+` LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}
