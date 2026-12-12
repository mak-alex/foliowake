package catalog

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
)

// PathMove описывает перенос корня между файловыми системами.
type PathMove struct {
	from, to, fromSep, toSep string
}

// NewPathMove учитывает разделитель исходного пути независимо от системы запуска.
func NewPathMove(from, to string) PathMove {
	oldSep := "/"
	if strings.HasPrefix(from, `\\`) || len(from) > 2 && from[1:3] == `:\` {
		oldSep = `\`
	}
	newSep := string(filepath.Separator)
	return PathMove{strings.TrimRight(from, oldSep), strings.TrimRight(to, newSep), oldSep, newSep}
}

func (m PathMove) applies() bool { return m.from != "" && (m.from != m.to || m.fromSep != m.toSep) }

// Path заменяет только сам корень или находящееся в нём имя.
func (m PathMove) Path(name string) string {
	if m.applies() && (name == m.from || strings.HasPrefix(name, m.from+m.fromSep)) {
		suffix := strings.ReplaceAll(name[len(m.from):], m.fromSep, m.toSep)
		if suffix == "" && strings.HasSuffix(m.to, ":") {
			suffix = m.toSep
		}
		return m.to + suffix
	}
	return name
}

// RelocatePaths переносит физические указатели, сохраняя идентификаторы и пользовательские данные.
func (s *Store) RelocatePaths(ctx context.Context, moves []PathMove) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	owned := func(col string) string {
		return "(" + col + "=@old OR substr(" + col + ",1,length(@old)+1)=@old||@old_sep)"
	}
	relocate := func(col string) string {
		return "CASE WHEN " + owned(col) + " THEN @new||replace(substr(" + col + ",length(@old)+1),@old_sep,@new_sep) ELSE " + col + " END"
	}
	path, archive := `json_extract(location,'$.path')`, `json_extract(location,'$.archive')`
	updates := []string{
		`UPDATE books SET archive=` + relocate("archive") + `, cover_path=` + relocate("cover_path") +
			`, location=json_patch(location,json_object('path',` + relocate(path) + `,'archive',` + relocate(archive) + `)) WHERE ` +
			owned("archive") + ` OR ` + owned("cover_path") + ` OR ` + owned(path) + ` OR ` + owned(archive),
		`UPDATE metadata_history SET cover_before=` + relocate("cover_before") + `, cover_after=` + relocate("cover_after") +
			` WHERE ` + owned("cover_before") + ` OR ` + owned("cover_after"),
		`UPDATE text_archive_versions SET path=` + relocate("path") + ` WHERE ` + owned("path"),
	}
	for _, move := range moves {
		if !move.applies() {
			continue
		}
		for _, query := range updates {
			if _, err = tx.ExecContext(ctx, query, sql.Named("old", move.from), sql.Named("new", move.to), sql.Named("old_sep", move.fromSep), sql.Named("new_sep", move.toSep)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
