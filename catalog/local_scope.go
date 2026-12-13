package catalog

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"libreshelf/source"
)

type localSourceScope struct {
	condition string
	args      []any
	sourceIDs []any
}

type localSourceScopeKey struct{}
type localFolderScopeKey struct{}

// WithLocalSourceScope ограничивает гостевое чтение текущими путями опубликованных источников.
func WithLocalSourceScope(ctx context.Context, sources []source.Definition) context.Context {
	var scope localSourceScope
	var choices []string
	const loosePath = `json_extract(b.location,'$.path')`
	for _, def := range sources {
		if def.ID == "" || def.Path == "" || (def.Kind != "files" && def.Kind != "inpx") {
			continue
		}
		root := def.Path
		if def.Kind == "inpx" {
			root = def.ArchiveRoot
			if root == "" {
				root = filepath.Dir(def.Path)
			}
		}
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		scope.sourceIDs = append(scope.sourceIDs, def.ID)
		lower, upper := localPathRange(root)
		// Отдельные ветви для архивов используют индекс (source_id, archive).
		if def.Kind == "files" {
			choices = append(choices, `(b.source_id=? AND b.archive=?)`)
			scope.args = append(scope.args, def.ID, root)
		}
		choices = append(choices, `(b.source_id=? AND b.archive>=? AND b.archive<?)`)
		scope.args = append(scope.args, def.ID, lower, upper)
		loose := loosePath + `>=? AND ` + loosePath + `<?`
		if def.Kind == "files" {
			loose = loosePath + `=? OR (` + loose + `)`
			scope.args = append(scope.args, def.ID, root, lower, upper)
		} else {
			scope.args = append(scope.args, def.ID, lower, upper)
		}
		choices = append(choices, `(b.source_id=? AND b.archive='' AND (`+loose+`))`)
	}
	scope.condition = ` AND 0`
	if len(choices) != 0 {
		scope.condition = ` AND b.index_deleted=0 AND COALESCE(json_extract(b.location,'$.url'),'')='' AND (` + strings.Join(choices, ` OR `) + `)`
	}
	return context.WithValue(ctx, localSourceScopeKey{}, scope)
}

func localPathRange(root string) (string, string) {
	separator := string(filepath.Separator)
	prefix := strings.TrimSuffix(root, separator)
	// Диапазон с разделителем исключает соседние папки с общим началом имени.
	return prefix + separator, prefix + string(filepath.Separator+1)
}

const folderBookRange = ` FROM books WHERE source_id=? AND source_key>=? AND source_key<?`

func folderBookRanges(sourceID, folder string) []any {
	bounds := folderBookKeyRanges(folder)
	return []any{sourceID, bounds[0][0], bounds[0][1], sourceID, bounds[1][0], bounds[1][1]}
}

func folderBookKeyRanges(folder string) [2][2]string {
	return [2][2]string{{"file:" + folder + "/", "file:" + folder + "0"}, {"zip:" + folder + "/", "zip:" + folder + "0"}}
}

// WithLocalFolderScope сужает выборку до вложенной папки действующего источника.
func WithLocalFolderScope(ctx context.Context, def source.Definition, folder string) (context.Context, error) {
	if def.Kind != "files" || def.ID == "" || def.Path == "" {
		return ctx, os.ErrInvalid
	}
	if err := source.ValidateINPXFolders([]string{folder}); err != nil {
		return ctx, err
	}
	root, err := filepath.Abs(filepath.Join(def.Path, filepath.FromSlash(folder)))
	if err != nil {
		return ctx, err
	}
	location, bounds := localFolderLocation(root)
	condition := ` AND b.rowid IN (SELECT rowid` + folderBookRange + ` UNION ALL SELECT rowid` + folderBookRange + `)` + location
	args := append(folderBookRanges(def.ID, folder), bounds...)
	return context.WithValue(ctx, localFolderScopeKey{}, localSourceScope{condition: condition, args: args}), nil
}

func localFolderLocation(root string) (string, []any) {
	lower, upper := localPathRange(root)
	return ` AND COALESCE(json_extract(b.location,'$.url'),'')=''
		AND (b.archive>=? AND b.archive<? OR b.archive='' AND json_extract(b.location,'$.path')>=? AND json_extract(b.location,'$.path')<?)`,
		[]any{lower, upper, lower, upper}
}

func restrictLocalBooks(ctx context.Context, query string, args []any) (string, []any) {
	scope, _ := ctx.Value(localSourceScopeKey{}).(localSourceScope)
	folder, _ := ctx.Value(localFolderScopeKey{}).(localSourceScope)
	return query + scope.condition + folder.condition, append(append(args, scope.args...), folder.args...)
}

func indexLocalBookScope(ctx context.Context, query string) string {
	if ctx.Value(localSourceScopeKey{}) != nil {
		return strings.Replace(query, "FROM books b ", "FROM books b INDEXED BY books_archive ", 1)
	}
	return query
}

const facetSequentialBooks = "FROM books b NOT INDEXED"

func (s *Store) facetBookSource(ctx context.Context) (string, error) {
	scope, scoped := ctx.Value(localSourceScopeKey{}).(localSourceScope)
	if !scoped {
		return "FROM books b", nil
	}
	indexed := "FROM books b INDEXED BY books_archive"
	if len(scope.sourceIDs) == 0 {
		return indexed, nil
	}
	var selected, total int64
	parameters := strings.Repeat("?,", len(scope.sourceIDs)-1) + "?"
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM books WHERE source_id IN (`+parameters+`)), (SELECT count(*) FROM books)`, scope.sourceIDs...).Scan(&selected, &total)
	if err != nil {
		return "", err
	}
	// Для большей части каталога последовательное чтение дешевле обхода разрозненных строк по индексу архивов.
	if selected > total/2 {
		return facetSequentialBooks, nil
	}
	return indexed, nil
}
