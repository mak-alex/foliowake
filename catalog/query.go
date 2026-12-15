package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"libreshelf/book"
	"libreshelf/source"

	"golang.org/x/text/unicode/norm"
)

const recordColumns = `b.id,b.source_id,b.source_key,b.library_id,b.metadata,b.format,b.text_encoding,b.size,b.location,b.availability,b.index_deleted,b.index_present,b.metadata_state,b.metadata_source,b.cover_source,b.added_at,b.updated_at,b.cover_path,b.cover_mime,COALESCE(r.favorite,0),COALESCE(r.status,'unread'),COALESCE(r.rating,0),COALESCE(r.position,'{}'),COALESCE(r.updated_at,0)`
const legacyRecordFrom = ` FROM books b LEFT JOIN reading_states r ON r.book_id=b.id `
const recordFrom = ` FROM books b` + readingJoin
const readingJoin = ` LEFT JOIN reading_states r ON r.book_id=b.id AND r.account_id=? `
const getRecordSQL = `SELECT ` + recordColumns + recordFrom + `WHERE b.id=? AND ` + bookVisibility
const cardHasDetails = `(cover_path<>'' OR trim(description,char(9,10,13,32,160))<>'')`
const narrowCatalogPage = 4096
const bookFacetCountsGroup = ` GROUP BY account_id,language,format,source_id`
const bookFacetCountsSQL = `SELECT language,format,source_id,count(*) FROM books b WHERE ` + bookVisibility + bookFacetCountsGroup

type scanner interface{ Scan(...any) error }

func scanRecord(row scanner) (Record, error) {
	var r Record
	var metadata, location, position string
	err := row.Scan(&r.ID, &r.SourceID, &r.Key, &r.LibraryID, &metadata, &r.Format, &r.TextEncoding, &r.Size, &location, &r.Availability, &r.IndexDeleted, &r.IndexPresent, &r.MetadataState, &r.MetadataSource, &r.CoverSource, &r.AddedAt, &r.UpdatedAt, &r.CoverPath, &r.CoverMIME, &r.State.Favorite, &r.State.Status, &r.State.Rating, &position, &r.State.UpdatedAt)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(metadata), &r.Metadata); err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(location), &r.Location); err != nil {
		return r, err
	}
	if r.Format == "cbr" || r.Format == "cbz" {
		r.SeriesGroup = source.ComicSeriesGroup(r.Metadata, r.SourceID, r.Location)
	}
	err = json.Unmarshal([]byte(position), &r.State.Position)
	return r, err
}

// Get возвращает конкретный ресурс и независимое состояние чтения.
func (s *Store) Get(ctx context.Context, id string) (Record, error) {
	return s.withRecordAliases(s.getRecord(ctx, id))
}

// getRecord не читает настройки вариантов названий под блокировкой записи.
func (s *Store) getRecord(ctx context.Context, id string) (Record, error) {
	query, args := restrictLocalBooks(ctx, getRecordSQL, []any{ProfileID(ctx), id, ProfileID(ctx)})
	return scanRecord(s.db.QueryRowContext(ctx, query, args...))
}

func (s *Store) withRecordAliases(record Record, err error) (Record, error) {
	if err == nil && (record.Format == "cbz" || record.Format == "cbr") {
		attachComicAliases(&record, s.comicAliasRules())
	}
	return record, err
}

// Search выполняет полнотекстовый запрос метаданных с серверной пагинацией.
func (s *Store) Search(ctx context.Context, q Query) (Page[Record], error) {
	return s.search(ctx, q, true, true)
}

// SearchItems возвращает ограниченную выборку без подсчёта всех совпадений.
func (s *Store) SearchItems(ctx context.Context, q Query) ([]Record, error) {
	page, err := s.search(ctx, q, true, false)
	return page.Items, err
}

// ContinueReading сохраняет хронологию сеансов при возврате к чтению.
func (s *Store) ContinueReading(ctx context.Context, q Query) (Page[Record], error) {
	q.Status, q.Sort = "reading", "recent"
	return s.search(ctx, q, false, true)
}

func (s *Store) search(ctx context.Context, q Query, preferDetails, count bool) (Page[Record], error) {
	if q.Limit <= 0 {
		q.Limit = 60
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	out := Page[Record]{Items: []Record{}, Limit: q.Limit, Offset: q.Offset}
	aliasRules := s.comicAliasRules()
	issueSearch, exact, prefix := prepareBookSearch(&q, aliasRules)
	where, args, err := scopedWhere(ctx, q)
	if err != nil {
		return out, err
	}
	countFrom := ` FROM books b `
	countArgs := args
	profileArgs := append([]any{ProfileID(ctx)}, args...)
	if q.Status != "" || q.Favorite != nil || q.Rules != nil {
		countFrom = recordFrom
		countArgs = profileArgs
	}
	from := recordFrom
	stateRequired := (q.Status != "" && q.Status != "unread") || (q.Favorite != nil && *q.Favorite)
	ftsScan := !issueSearch && !stateRequired && q.Series == "" && strings.TrimSpace(q.Q) != ""
	aliasRows := len(q.comicAliasMatches)+len(q.comicLiteralAliasMatches) > 0 && !stateRequired
	switch {
	case stateRequired:
		from = ` FROM reading_states r CROSS JOIN books b ON b.id=r.book_id `
		where = ` WHERE r.account_id=? AND ` + strings.TrimPrefix(where, ` WHERE `)
		countFrom = from
		countArgs = profileArgs
	case aliasRows:
		from = strings.Replace(from, "FROM books b ", "FROM books b NOT INDEXED ", 1)
		countFrom = strings.Replace(countFrom, "FROM books b ", "FROM books b NOT INDEXED ", 1)
	case q.Series != "":
		from = strings.Replace(from, "FROM books b ", "FROM books b INDEXED BY books_series_lookup ", 1)
		countFrom = strings.Replace(countFrom, "FROM books b ", "FROM books b INDEXED BY books_series_lookup ", 1)
	case issueSearch:
		from = strings.Replace(from, "FROM books b ", "FROM books b INDEXED BY books_comic_issues ", 1)
		countFrom = strings.Replace(countFrom, "FROM books b ", "FROM books b INDEXED BY books_comic_issues ", 1)
	}
	if ftsScan && !aliasRows {
		countFrom = strings.Replace(countFrom, "FROM books b ", "FROM books b NOT INDEXED ", 1)
	} else if !aliasRows && !issueSearch && q.SourceID == "" && q.Series == "" && !stateRequired {
		countFrom = indexLocalBookScope(ctx, countFrom)
	}
	if count {
		if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+countFrom+where, countArgs...).Scan(&out.Total); err != nil {
			return out, err
		}
		if int64(q.Offset) >= out.Total {
			return out, nil
		}
	}
	order := `b.added_at DESC,b.id`
	switch q.Sort {
	case "title":
		order = `b.title_norm,b.id`
	case "author":
		order = `b.author_norm,b.title_norm,b.id`
	case "series":
		order = `b.series,` + leadAuthor("b") + `,b.language,` + seriesPosition("b")
	case "progress":
		order = `COALESCE(r.fraction,0) DESC,b.title_norm,b.id`
	case "recent":
		order = `COALESCE(r.updated_at,0) DESC,b.id`
	}
	if q.Sort == "series" && q.Series != "" {
		order = seriesPosition("b")
		if q.SeriesGroup != "" && q.SeriesGroup != booksSeriesGroup {
			order = comicPosition("b")
		}
	} else if preferDetails {
		order = cardHasDetails + ` DESC,` + order
		if count && out.Total < narrowCatalogPage {
			// Для небольшой выборки SQLite сначала применяет индекс фильтра.
			order = `+` + order
		}
	}
	if ftsScan && !aliasRows && (!count || out.Total < narrowCatalogPage) {
		from = strings.Replace(from, "FROM books b ", "FROM books b NOT INDEXED ", 1)
	}
	matchOrder := ""
	for _, match := range []string{exact, prefix} {
		if match != "" {
			matchOrder += `b.rowid IN (SELECT rowid FROM books_fts WHERE books_fts MATCH ?) DESC,`
			profileArgs = append(profileArgs, match)
		}
	}
	query := `SELECT ` + recordColumns + from + where + ` ORDER BY ` + matchOrder + order + ` LIMIT ? OFFSET ?`
	args = append(profileArgs, q.Limit, q.Offset)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return out, err
		}
		attachComicAliases(&r, aliasRules)
		out.Items = append(out.Items, r)
	}
	return out, rows.Err()
}

func scopedWhere(ctx context.Context, q Query) (string, []any, error) {
	where, args, err := buildWhere(q)
	if err != nil {
		return "", nil, err
	}
	profile := ProfileID(ctx)
	where += ` AND ` + bookVisibility
	args = append(args, profile)
	where, args = restrictLocalBooks(ctx, where, args)
	if q.CollectionID == "" || q.HiddenCopies {
		where, args = restrictHiddenCopies(ctx, where, args, q.HiddenCopies)
	}
	if q.CollectionID != "" {
		where += ` AND EXISTS(SELECT 1 FROM collections WHERE id=? AND account_id=?)`
		args = append(args, q.CollectionID, profile)
	}
	return where, args, nil
}

// collectionBookFilter применяет сохранённую полку в терминах обычного запроса каталога.
func (s *Store) collectionBookFilter(ctx context.Context, id string) (string, []any, error) {
	if id == "" {
		return "", nil, nil
	}
	collection, err := s.CollectionDetails(ctx, id)
	if err != nil {
		return "", nil, err
	}
	q := Query{CollectionID: id}
	if collection.Query != "" {
		values, err := url.ParseQuery(strings.TrimPrefix(collection.Query, "?"))
		if err != nil {
			return "", nil, err
		}
		q, err = QueryFromValues(values)
		if err != nil {
			return "", nil, err
		}
		prepareBookSearch(&q, s.comicAliasRules())
	}
	where, args, err := scopedWhere(ctx, q)
	return ` AND b.id IN (SELECT b.id` + recordFrom + where + `)`, append([]any{ProfileID(ctx)}, args...), err
}

func buildWhere(q Query) (string, []any, error) {
	parts := []string{"1=1"}
	args := []any{}
	if issue, ok := book.ParseComicIssueSearch(q.Q); ok {
		parts = append(parts, comicFormats("b"), comicIssue("b")+`=?`)
		args = append(args, issue.Issue)
		if len(q.comicAliasMatches)+len(q.comicLiteralAliasMatches) > 0 {
			rows := `SELECT comic.rowid FROM books comic INDEXED BY books_comic_alias_lookup WHERE comic.format IN ('cbr','cbz')`
			var values []any
			if issue.Series != "" {
				rows += ` AND comic_series_name(CAST(comic.series AS TEXT))=?`
				values = append(values, issue.Series)
			}
			if issue.Volume != "" {
				rows += ` AND json_extract(comic.metadata,'$.series_volume')=?`
				values = append(values, issue.Volume)
			}
			rows, values = appendComicAliasRows(rows, values, q.comicAliasMatches, issue.Volume)
			rows, values = appendComicAliasRows(rows, values, q.comicLiteralAliasMatches, "")
			parts, args = append(parts, `b.rowid IN (`+rows+`)`), append(args, values...)
		} else {
			if issue.Series != "" {
				parts = append(parts, `comic_series_name(CAST(b.series AS TEXT))=?`)
				args = append(args, issue.Series)
			}
			if issue.Volume != "" {
				parts = append(parts, `json_extract(b.metadata,'$.series_volume')=?`)
				args = append(args, issue.Volume)
			}
		}
	} else if strings.TrimSpace(q.Q) != "" {
		match := q.metadataMatch
		if match == "" {
			match = searchTerms(q.Q)
		}
		if match == "" {
			parts = append(parts, "0=1")
		} else {
			rows, values := appendComicAliasRows(`SELECT rowid FROM books_fts WHERE books_fts MATCH ?`, []any{match}, q.comicAliasMatches, "")
			parts, args = append(parts, `b.rowid IN (`+rows+`)`), append(args, values...)
		}
	}
	in := func(column string, values []string) {
		if len(values) == 0 {
			return
		}
		marks := make([]string, 0, len(values))
		for _, v := range values {
			if v != "" {
				marks = append(marks, "?")
				args = append(args, v)
			}
		}
		if len(marks) > 0 {
			parts = append(parts, column+" IN ("+strings.Join(marks, ",")+")")
		}
	}
	in("b.language", q.Languages)
	in("b.format", q.Formats)
	if q.Author != "" {
		parts = append(parts, `b.id IN (SELECT m.book_id FROM book_author_memberships m JOIN bibliography_authors a ON a.id=m.author_id WHERE a.name=?)`)
		args = append(args, q.Author)
	}
	if q.Series != "" {
		// SQLite применяет частичный индекс серии лишь при явном предикате его области.
		parts = append(parts, `b.series<>'' AND b.series=?`)
		args = append(args, q.Series)
	}
	if q.SeriesGroup == booksSeriesGroup {
		parts = append(parts, `NOT (`+comicFormats("b")+`)`)
	} else if q.SeriesGroup != "" {
		parts = append(parts, comicFormats("b"), comicGroup("b")+`=?`)
		args = append(args, q.SeriesGroup)
	}
	if q.SeriesAuthor != nil {
		parts = append(parts, leadAuthor("b")+`=?`)
		args = append(args, *q.SeriesAuthor)
	}
	if q.SeriesLanguage != "" {
		parts = append(parts, `b.language=?`)
		args = append(args, q.SeriesLanguage)
	}
	if len(q.Genres) > 0 {
		marks := make([]string, len(q.Genres))
		for i, g := range q.Genres {
			marks[i] = "?"
			args = append(args, g)
		}
		parts = append(parts, `b.id IN (SELECT g.book_id FROM book_genres g WHERE g.genre IN (`+strings.Join(marks, ",")+`))`)
	}
	if q.Status != "" {
		if q.Status == "unread" {
			parts = append(parts, `COALESCE(r.status,'unread')=?`)
		} else {
			parts = append(parts, `r.status=?`)
		}
		args = append(args, q.Status)
	}
	if q.Favorite != nil {
		if *q.Favorite {
			parts = append(parts, `r.favorite=?`)
		} else {
			parts = append(parts, `COALESCE(r.favorite,0)=?`)
		}
		args = append(args, *q.Favorite)
	}
	if q.SourceID != "" {
		parts = append(parts, `b.source_id=?`)
		args = append(args, q.SourceID)
	}
	if q.CollectionID != "" {
		parts = append(parts, `b.id IN (SELECT cb.book_id FROM collection_books cb WHERE cb.collection_id=?)`)
		args = append(args, q.CollectionID)
	}
	if q.IndexDeleted != nil {
		parts = append(parts, `b.index_deleted=?`)
		args = append(args, *q.IndexDeleted)
	}
	if !q.IncludeDeleted {
		parts = append(parts, `b.index_deleted=0`)
	}
	if q.LocalOriginals {
		// Для отдельных файлов INPX наличие проверяется при выдаче каталога.
		parts = append(parts, `b.index_present=1 AND (b.availability='present' OR (b.availability='unknown' AND b.archive=''))`)
	}
	if q.Availability != "" {
		parts = append(parts, `b.availability=?`)
		args = append(args, q.Availability)
	}
	clause, parameters, err := compileRules(q.Rules)
	if err != nil {
		return "", nil, err
	}
	if clause != "" {
		parts = append(parts, "("+clause+")")
		args = append(args, parameters...)
	}
	return " WHERE " + strings.Join(parts, " AND "), args, nil
}

func searchTerms(q string) string {
	if len(q) > 2048 {
		q = q[:2048]
	}
	words := strings.FieldsFunc(norm.NFC.String(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) > 20 {
		words = words[:20]
	}
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " AND ")
}

// Facets перечисляет только значения реально имеющихся записей.
func (s *Store) Facets(ctx context.Context) (Facets, error) {
	out := Facets{Languages: []Facet{}, Genres: []Facet{}, Formats: []Facet{}, Sources: []Facet{}, Statuses: []Facet{}}
	profile := ProfileID(ctx)
	books, err := s.facetBookSource(ctx)
	if err != nil {
		return out, err
	}
	var streamed bool
	if books == facetSequentialBooks {
		streamed, err = s.streamBookFacets(ctx, &out)
		if err != nil {
			return out, err
		}
	}
	if !streamed {
		if err := s.bookFacets(ctx, profile, books, &out); err != nil {
			return out, err
		}
	}
	read := func(query string, args []any, dst *[]Facet) error {
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f Facet
			if err = rows.Scan(&f.Value, &f.Count); err != nil {
				return err
			}
			f.Label = f.Value
			*dst = append(*dst, f)
		}
		return rows.Err()
	}
	scoped := ctx.Value(localSourceScopeKey{}) != nil
	if !streamed {
		// Один список исключений сокращает проверки для каждой связи книги с жанром.
		genreWhere := `SELECT genre,count(*) FROM book_genres WHERE book_id NOT IN (
			SELECT id FROM books WHERE account_id>'' AND account_id<>?
			UNION ALL ` + hiddenCopyIDs + `)`
		where, args := restrictLocalBooks(ctx, bookVisibility, []any{profile})
		if where != bookVisibility {
			genreWhere = `SELECT g.genre,count(*) ` + books + ` CROSS JOIN book_genres g ON g.book_id=b.id WHERE ` + where
		} else {
			args = append(args, profile)
		}
		if err := read(genreWhere+` GROUP BY genre ORDER BY count(*) DESC LIMIT 1000`, args, &out.Genres); err != nil {
			return out, err
		}
	}
	statusWhere := `SELECT status,count(*) FROM reading_states WHERE account_id=? AND status<>'unread'`
	statusArgs := []any{profile}
	if !scoped {
		statusWhere += ` AND book_id NOT IN (` + hiddenCopyIDs + `)`
		statusArgs = append(statusArgs, profile)
	}
	if err := read(statusWhere+` GROUP BY status`, statusArgs, &out.Statuses); err != nil {
		return out, err
	}
	unread := out.Total
	for _, status := range out.Statuses {
		unread -= status.Count
	}
	if unread < 0 {
		unread = 0
	}
	out.Statuses = append(out.Statuses, Facet{Value: "unread", Label: "unread", Count: unread})
	return out, nil
}

func (s *Store) bookFacets(ctx context.Context, profile, books string, out *Facets) error {
	// Порядок группировки соответствует покрывающему индексу, чтобы SQLite не сортировала строки всей коллекции.
	query := strings.Replace(strings.TrimSuffix(bookFacetCountsSQL, bookFacetCountsGroup), "FROM books b", books, 1)
	query, args := restrictLocalBooks(ctx, query, []any{profile})
	query, args = restrictHiddenCopies(ctx, query, args, false)
	rows, err := s.db.QueryContext(ctx, query+bookFacetCountsGroup, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	languages, formats, sources := map[string]int64{}, map[string]int64{}, map[string]int64{}
	for rows.Next() {
		var language, format, source string
		var count int64
		if err := rows.Scan(&language, &format, &source, &count); err != nil {
			return err
		}
		languages[language] += count
		formats[format] += count
		sources[source] += count
		out.Total += count
	}
	if err := rows.Err(); err != nil {
		return err
	}
	out.Languages = sortedFacets(languages, true)
	out.Formats = sortedFacets(formats, true)
	out.Sources = sortedFacets(sources, false)
	return nil
}

func sortedFacets(counts map[string]int64, byCount bool) []Facet {
	result := make([]Facet, 0, len(counts))
	for value, count := range counts {
		result = append(result, Facet{Value: value, Label: value, Count: count})
	}
	sort.Slice(result, func(i, j int) bool {
		if byCount && result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].Value < result[j].Value
	})
	return result
}

// Stats читает агрегаты без загрузки записей в приложение.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var out Stats
	profile := ProfileID(ctx)
	err := s.db.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(availability='missing'),0),
		COALESCE(sum(availability='unknown'),0),COALESCE(sum(index_deleted),0),count(DISTINCT source_id)
		FROM books b WHERE `+bookVisibility, profile).Scan(&out.Books, &out.Missing, &out.Unverified, &out.Deleted, &out.Sources)
	if err != nil {
		return out, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(sum(status='reading'),0),COALESCE(sum(status='finished'),0),
		COALESCE(sum(favorite),0) FROM reading_states WHERE account_id=?`, profile).Scan(&out.Reading, &out.Finished, &out.Favorites)
	if err != nil {
		return out, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM annotations WHERE account_id=?),
		(SELECT count(*) FROM collections WHERE account_id=?)`, profile, profile).Scan(&out.Notes, &out.Collections)
	return out, err
}

// Unenriched группирует ограниченную порцию по архиву, сокращая повторное открытие ZIP.
func (s *Store) Unenriched(ctx context.Context, sourceID string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 10000 {
		limit = 10000
	}
	q := `SELECT id FROM books WHERE account_id='' AND index_deleted=0 AND metadata_state IN ('basic','failed') AND availability NOT IN ('missing','offline','error')`
	args := []any{}
	if sourceID != "" {
		q += ` AND source_id=?`
		args = append(args, sourceID)
	}
	q += ` ORDER BY CASE WHEN metadata_state='basic' THEN 0 ELSE 1 END, source_id, COALESCE(json_extract(location,'$.archive'),json_extract(location,'$.path'),json_extract(location,'$.url'),''), source_key LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// IsNotFound позволяет адаптерам одинаково обрабатывать отсутствие записи.
func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// Integrity проверяет физическую согласованность SQLite для диагностической команды.
func (s *Store) Integrity(ctx context.Context) error {
	var value string
	if err := s.db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&value); err != nil {
		return err
	}
	if value != "ok" {
		return fmt.Errorf("нарушена целостность: %s", value)
	}
	return nil
}
