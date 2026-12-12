package catalog

import (
	"context"
	"database/sql"
)

const enrichArchiveLimit = 3

const archiveEligibility = `account_id='' AND archive<>'' AND index_deleted=0
	AND availability NOT IN ('missing','offline','error','remote')
	AND COALESCE(json_extract(location,'$.url'),'')='' AND metadata_state=?`

type enrichArchive struct {
	source, path string
	ids          []string
}

// UnenrichedArchives распределяет одну порцию локальных ZIP между исполнителями.
// Состав порции одинаков при любом числе исполнителей, а один путь принадлежит одной полосе.
func (s *Store) UnenrichedArchives(ctx context.Context, sourceID string, limit, workers int) ([][]string, error) {
	if limit <= 0 {
		limit = 100
	}
	remaining := min(limit, 10000)
	workers = min(max(workers, 1), enrichArchiveLimit)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	lanes := make([][]string, 0, workers)
	owners := make(map[string]int)
	for _, state := range []string{"basic", "failed"} {
		find := `SELECT source_id,archive FROM books INDEXED BY books_archive WHERE ` + archiveEligibility
		if sourceID != "" {
			find += ` AND source_id=? AND archive>? ORDER BY archive LIMIT 1`
		} else {
			find += ` AND (source_id,archive)>(?,?) ORDER BY source_id,archive LIMIT 1`
		}
		cursor := enrichArchive{}
		exhausted := false
		for remaining > 0 && !exhausted {
			groups := make([]enrichArchive, 0, enrichArchiveLimit)
			var aliases []enrichArchive
			seen := make(map[string]bool)
			for len(groups) < min(enrichArchiveLimit, remaining) {
				var next enrichArchive
				seekSource := cursor.source
				if sourceID != "" {
					seekSource = sourceID
				}
				err = tx.QueryRowContext(ctx, find, state, seekSource, cursor.path).Scan(&next.source, &next.path)
				if err == sql.ErrNoRows {
					exhausted = true
					break
				}
				if err != nil {
					return nil, err
				}
				cursor = next
				if seen[next.path] {
					if len(aliases) < remaining {
						aliases = append(aliases, next)
					}
					continue
				}
				seen[next.path] = true
				groups = append(groups, next)
			}
			for i := range groups {
				left := len(groups) - i
				quota := (remaining + left - 1) / left
				loaded, err := groups[i].read(ctx, tx, state, quota)
				if err != nil {
					return nil, err
				}
				remaining -= loaded
			}
			groups = append(groups, aliases...)
			for i := range groups {
				if remaining > 0 {
					loaded, err := groups[i].read(ctx, tx, state, remaining)
					if err != nil {
						return nil, err
					}
					remaining -= loaded
				}
				group := groups[i]
				if len(group.ids) == 0 {
					continue
				}
				lane, seen := owners[group.path]
				if !seen {
					if len(lanes) < workers {
						lane = len(lanes)
						lanes = append(lanes, nil)
					} else {
						for j := range lanes {
							if len(lanes[j]) < len(lanes[lane]) {
								lane = j
							}
						}
					}
					owners[group.path] = lane
				}
				lanes[lane] = append(lanes[lane], group.ids...)
			}
		}
	}
	return lanes, nil
}

func (a *enrichArchive) read(ctx context.Context, tx *sql.Tx, state string, limit int) (int, error) {
	const stem = `substr(member,1,length(member)-4)`
	const numeric = `CASE WHEN lower(substr(member,-4))='.fb2' AND ` + stem + ` GLOB '[0-9]*' AND ` + stem + ` NOT GLOB '*[^0-9]*' THEN ltrim(` + stem + `,'0') END`
	rows, err := tx.QueryContext(ctx, `SELECT id FROM (
		SELECT id,member,source_key,`+numeric+` AS number FROM books INDEXED BY books_archive
		WHERE `+archiveEligibility+` AND source_id=? AND archive=?)
		ORDER BY length(number) NULLS LAST,number,member,source_key LIMIT ? OFFSET ?`, state, a.source, a.path, limit, len(a.ids))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	loaded := 0
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return 0, err
		}
		a.ids = append(a.ids, id)
		loaded++
	}
	return loaded, rows.Err()
}
