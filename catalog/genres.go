package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// Genres возвращает только жанры книг, доступных в текущей выборке.
// Переданные ключи также учитывают совпадение с переводом жанра.
func (s *Store) Genres(ctx context.Context, q Query, aliases []string) (Page[Facet], error) {
	name := strings.TrimSpace(q.Q)
	q.Q = ""
	where, args, err := scopedWhere(ctx, q)
	if err != nil {
		return Page[Facet]{}, err
	}
	if name != "" {
		keys, err := json.Marshal(aliases)
		if err != nil {
			return Page[Facet]{}, err
		}
		where += " AND (instr(lower(g.genre),lower(?)) > 0 OR g.genre IN (SELECT value FROM json_each(?)))"
		args = append(args, name, string(keys))
	}
	join, args := bibliographyState(ctx, q, args)
	grouped := "SELECT g.genre,count(*) FROM books b " + join + " JOIN book_genres g ON g.book_id=b.id " + where + " GROUP BY g.genre"
	return bibliographyPage(ctx, s.db, q, grouped, "genre COLLATE NOCASE,genre", args, func(rows *sql.Rows, total *int64) (Facet, error) {
		var item Facet
		err := rows.Scan(&item.Value, &item.Count, total)
		item.Label = item.Value
		return item, err
	})
}
