package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const (
	maxRuleJSONBytes  = 4096
	maxRuleTextBytes  = 512
	maxRuleDepth      = 6
	maxRuleNodes      = 32
	legacyShelfLength = 4096
)

// Rule представляет логическую группу либо условие над разрешённым полем каталога.
type Rule struct {
	Op       string          `json:"op"`
	Children []Rule          `json:"children,omitempty"`
	Field    string          `json:"field,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
	Min      *int64          `json:"min,omitempty"`
	Max      *int64          `json:"max,omitempty"`
}

func parseRules(raw string) (*Rule, error) {
	if len(raw) > maxRuleJSONBytes {
		return nil, errors.New("выражение rules превышает допустимый размер")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var root *Rule
	if err := decoder.Decode(&root); err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	if root == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("rules должен содержать одно дерево условий")
	}
	if _, _, err := compileRules(root); err != nil {
		return nil, err
	}
	return root, nil
}

// ValidateCollectionQuery проверяет сохраняемый запрос с учётом кодирования дерева условий в URL.
func ValidateCollectionQuery(raw string) error {
	if len(raw) > 3*maxRuleJSONBytes+legacyShelfLength {
		return errors.New("условия коллекции слишком длинные")
	}
	values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
	if err != nil {
		return fmt.Errorf("условия коллекции: %w", err)
	}
	if values.Has("folder_id") {
		return errors.New("выбранную подпапку пока нельзя сохранить в условиях коллекции")
	}
	if !values.Has("rules") && len(raw) > legacyShelfLength {
		return errors.New("условия коллекции слишком длинные")
	}
	_, err = QueryFromValues(values)
	return err
}

func compileRules(root *Rule) (string, []any, error) {
	if root == nil {
		return "", nil, nil
	}
	remaining := maxRuleNodes
	clause, args, err := compileRule(*root, 1, &remaining)
	if err != nil {
		return "", nil, fmt.Errorf("rules: %w", err)
	}
	return clause, args, nil
}

func compileRule(node Rule, depth int, remaining *int) (string, []any, error) {
	if depth > maxRuleDepth || *remaining == 0 {
		return "", nil, errors.New("слишком много условий или уровней вложенности")
	}
	*remaining--
	switch node.Op {
	case "and", "or", "not":
		if node.Field != "" || len(node.Value) != 0 || node.Min != nil || node.Max != nil || len(node.Children) == 0 {
			return "", nil, fmt.Errorf("операция %s требует только вложенные условия", node.Op)
		}
		if node.Op == "not" && len(node.Children) != 1 {
			return "", nil, errors.New("операция not требует одно вложенное условие")
		}
		parts := make([]string, 0, min(len(node.Children), maxRuleNodes))
		var args []any
		for _, child := range node.Children {
			part, values, err := compileRule(child, depth+1, remaining)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, "("+part+")")
			args = append(args, values...)
		}
		if node.Op == "not" {
			return "NOT " + parts[0], args, nil
		}
		return strings.Join(parts, " "+strings.ToUpper(node.Op)+" "), args, nil
	case "eq", "match", "range":
		if len(node.Children) != 0 {
			return "", nil, fmt.Errorf("операция %s принимает одно поле", node.Op)
		}
		return compileLeaf(node)
	default:
		return "", nil, fmt.Errorf("неизвестная операция %q", node.Op)
	}
}

const (
	ruleString = iota
	ruleBool
	ruleNumber
)

const ruleYear = `trim(COALESCE(json_extract(b.metadata,'$.year'),''))`

type ruleField struct {
	column string
	kind   int
	equal  string
	match  string
}

var catalogRuleFields = map[string]ruleField{
	"title":           {column: "b.title", match: "title"},
	"series":          {column: "b.series", match: "series"},
	"description":     {column: "b.description", match: "description"},
	"language":        {column: "b.language"},
	"format":          {column: "b.format"},
	"status":          {column: "COALESCE(r.status,'unread')"},
	"source_id":       {column: "b.source_id"},
	"availability":    {column: "b.availability"},
	"author":          {equal: `b.id IN (SELECT m.book_id FROM book_author_memberships m JOIN bibliography_authors a ON a.id=m.author_id WHERE a.name=?)`, match: "author"},
	"genre":           {equal: `b.id IN (SELECT book_id FROM book_genres WHERE genre=?)`},
	"favorite":        {column: "COALESCE(r.favorite,0)", kind: ruleBool},
	"has_cover":       {column: "(b.cover_path<>'')", kind: ruleBool},
	"has_description": {column: "(trim(b.description)<>'')", kind: ruleBool},
	"index_deleted":   {column: "b.index_deleted", kind: ruleBool},
	"rating":          {column: "COALESCE(r.rating,0)", kind: ruleNumber},
	"added_at":        {column: "b.added_at", kind: ruleNumber},
	"year": {column: `CASE WHEN length(` + ruleYear + `) BETWEEN 1 AND 4 AND ` + ruleYear + ` NOT GLOB '*[^0-9]*'
		AND CAST(` + ruleYear + ` AS INTEGER)>0 THEN CAST(` + ruleYear + ` AS INTEGER) END`, kind: ruleNumber},
}

func compileLeaf(node Rule) (string, []any, error) {
	field, known := catalogRuleFields[node.Field]
	if !known {
		return "", nil, fmt.Errorf("неизвестное поле %q", node.Field)
	}
	if node.Op == "range" {
		return compileRange(node, field)
	}
	if len(node.Value) == 0 || node.Min != nil || node.Max != nil {
		return "", nil, fmt.Errorf("операция %s требует одно значение", node.Op)
	}
	if node.Op == "match" {
		var value *string
		if field.match == "" || json.Unmarshal(node.Value, &value) != nil || value == nil || len(*value) > maxRuleTextBytes {
			return "", nil, fmt.Errorf("полнотекстовый поиск не принимает это значение для поля %s", node.Field)
		}
		terms := searchTerms(*value)
		if terms == "" {
			return "", nil, errors.New("укажите текст для полнотекстового сравнения")
		}
		if field.match == "author" {
			return `b.id IN (SELECT m.book_id FROM book_author_memberships m WHERE m.author_id IN (
				SELECT rowid FROM bibliography_authors_fts WHERE bibliography_authors_fts MATCH ?))`, []any{terms}, nil
		}
		return `b.rowid IN (SELECT rowid FROM books_fts WHERE books_fts MATCH ?)`, []any{field.match + " : (" + terms + ")"}, nil
	}
	var value any
	switch field.kind {
	case ruleBool:
		var flag *bool
		if json.Unmarshal(node.Value, &flag) != nil || flag == nil {
			return "", nil, fmt.Errorf("поле %s требует логическое значение", node.Field)
		}
		value = *flag
	case ruleNumber:
		var number *int64
		if json.Unmarshal(node.Value, &number) != nil || number == nil || !ruleNumberInRange(node.Field, *number) {
			return "", nil, fmt.Errorf("поле %s требует целое число в допустимом диапазоне", node.Field)
		}
		value = *number
	default:
		var text *string
		if json.Unmarshal(node.Value, &text) != nil || text == nil || strings.TrimSpace(*text) == "" || len(*text) > maxRuleTextBytes {
			return "", nil, fmt.Errorf("поле %s требует непустую строку", node.Field)
		}
		value = *text
	}
	if field.equal != "" {
		return field.equal, []any{value}, nil
	}
	return `COALESCE((` + field.column + `)=?,0)`, []any{value}, nil
}

func compileRange(node Rule, field ruleField) (string, []any, error) {
	if field.kind != ruleNumber || len(node.Value) > 0 || (node.Min == nil && node.Max == nil) {
		return "", nil, fmt.Errorf("для диапазона поля %s укажите одну или две числовые границы", node.Field)
	}
	var parts []string
	var args []any
	if node.Min != nil {
		if !ruleNumberInRange(node.Field, *node.Min) {
			return "", nil, fmt.Errorf("нижняя граница поля %s недопустима", node.Field)
		}
		parts = append(parts, "("+field.column+")>=?")
		args = append(args, *node.Min)
	}
	if node.Max != nil {
		if !ruleNumberInRange(node.Field, *node.Max) || (node.Min != nil && *node.Max < *node.Min) {
			return "", nil, fmt.Errorf("верхняя граница поля %s недопустима", node.Field)
		}
		parts = append(parts, "("+field.column+")<=?")
		args = append(args, *node.Max)
	}
	return "COALESCE((" + strings.Join(parts, " AND ") + "),0)", args, nil
}

func ruleNumberInRange(field string, value int64) bool {
	switch field {
	case "rating":
		return value >= 0 && value <= 5
	case "year":
		return value >= 1 && value <= 9999
	default:
		return value >= 0
	}
}
