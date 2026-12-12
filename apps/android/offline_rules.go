package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type localRule struct {
	Op       string          `json:"op"`
	Children []localRule     `json:"children"`
	Field    string          `json:"field"`
	Value    json.RawMessage `json:"value"`
	Min      *int64          `json:"min"`
	Max      *int64          `json:"max"`
}

func (rule localRule) matches(book localBook, depth int) bool {
	if depth > 6 {
		return false
	}
	switch rule.Op {
	case "and":
		return len(rule.Children) != 0 && !slices.ContainsFunc(rule.Children, func(child localRule) bool { return !child.matches(book, depth+1) })
	case "or":
		return slices.ContainsFunc(rule.Children, func(child localRule) bool { return child.matches(book, depth+1) })
	case "not":
		return len(rule.Children) == 1 && !rule.Children[0].matches(book, depth+1)
	}
	r := book.Record
	switch rule.Field {
	case "title":
		return rule.matchesText(r.Metadata.Title)
	case "series":
		return rule.matchesText(r.Metadata.Series)
	case "description":
		return rule.matchesText(r.Metadata.Description)
	case "language":
		return rule.matchesText(r.Metadata.Language)
	case "format":
		return rule.matchesText(r.Format)
	case "status":
		return rule.matchesText(r.State.Status)
	case "source_id":
		return rule.matchesText(r.SourceID)
	case "availability":
		return rule.matchesText(r.Availability)
	case "author":
		return slices.ContainsFunc(r.Metadata.Authors, rule.matchesText)
	case "genre":
		return slices.ContainsFunc(r.Metadata.Genres, rule.matchesText)
	case "favorite":
		return rule.matchesBool(r.State.Favorite)
	case "has_cover":
		return rule.matchesBool(book.CoverMIME != "")
	case "has_description":
		return rule.matchesBool(strings.TrimSpace(r.Metadata.Description) != "")
	case "index_deleted":
		return rule.matchesBool(r.IndexDeleted)
	case "rating":
		return rule.matchesNumber(int64(r.State.Rating))
	case "added_at":
		return rule.matchesNumber(r.AddedAt)
	case "year":
		year, err := strconv.ParseInt(strings.TrimSpace(r.Metadata.Year), 10, 64)
		return err == nil && year > 0 && year <= 9999 && rule.matchesNumber(year)
	}
	return false
}

func (rule localRule) matchesText(value string) bool {
	var expected *string
	if json.Unmarshal(rule.Value, &expected) != nil || expected == nil || strings.TrimSpace(*expected) == "" {
		return false
	}
	if rule.Op == "match" {
		return localTermsMatch(value, *expected)
	}
	return rule.Op == "eq" && value == *expected
}

func localTermsMatch(value, query string) bool {
	tokens := func(text string) []string {
		return strings.FieldsFunc(strings.ToLower(text), func(char rune) bool { return !unicode.IsLetter(char) && !unicode.IsDigit(char) })
	}
	actual, terms := tokens(value), tokens(query)
	terms = terms[:min(len(terms), 20)]
	return len(terms) != 0 && !slices.ContainsFunc(terms, func(term string) bool {
		return !slices.ContainsFunc(actual, func(word string) bool { return strings.HasPrefix(word, term) })
	})
}

func (rule localRule) matchesBool(value bool) bool {
	var expected *bool
	return rule.Op == "eq" && json.Unmarshal(rule.Value, &expected) == nil && expected != nil && value == *expected
}

func (rule localRule) matchesNumber(value int64) bool {
	if rule.Op == "range" {
		return (rule.Min != nil || rule.Max != nil) && (rule.Min == nil || *rule.Min <= value) && (rule.Max == nil || value <= *rule.Max)
	}
	var expected *int64
	return rule.Op == "eq" && json.Unmarshal(rule.Value, &expected) == nil && expected != nil && value == *expected
}
