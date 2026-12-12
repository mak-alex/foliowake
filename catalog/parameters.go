package catalog

import (
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
)

// QueryFromValues задаёт единое представление сохранённых запросов для HTTP, GUI и TUI.
func QueryFromValues(values url.Values) (Query, error) {
	q := Query{Q: values.Get("q"), Languages: values["language"], Formats: values["format"], Genres: values["genre"], Status: values.Get("status"), SourceID: values.Get("source_id"), CollectionID: values.Get("collection_id"), IncludeDeleted: values.Get("include_deleted") == "true", Availability: values.Get("availability"), Sort: values.Get("sort"), Limit: 60}
	q.Author = values.Get("author")
	q.Series = values.Get("series")
	q.HiddenCopies = values.Get("hidden_copies") == "true"
	q.SeriesGroup = values.Get("series_group")
	if q.SeriesGroup != "" && (q.Series == "" || len(q.SeriesGroup) > 32) {
		return q, errors.New("некорректная группа серии")
	}
	q.SeriesLanguage = values.Get("series_language")
	if values.Has("series_author") {
		name := values.Get("series_author")
		q.SeriesAuthor = &name
	}
	var err error
	if rules, exists := values["rules"]; exists {
		if len(rules) != 1 {
			return q, errors.New("rules должен встречаться в запросе один раз")
		}
		q.Rules, err = parseRules(rules[0])
		if err != nil {
			return q, err
		}
	}
	if values.Get("limit") != "" {
		q.Limit, err = strconv.Atoi(values.Get("limit"))
		if err != nil {
			return q, err
		}
	}
	if values.Get("offset") != "" {
		q.Offset, err = strconv.Atoi(values.Get("offset"))
		if err != nil {
			return q, err
		}
	}
	if values.Get("index_deleted") != "" {
		value, e := strconv.ParseBool(values.Get("index_deleted"))
		if e != nil {
			return q, e
		}
		q.IndexDeleted = &value
		q.IncludeDeleted = true
	}
	if values.Get("favorite") != "" {
		value, e := strconv.ParseBool(values.Get("favorite"))
		if e != nil {
			return q, e
		}
		q.Favorite = &value
	}
	return q, nil
}

// Values сериализует фильтры без сведений о текущей странице для умной коллекции.
func (q Query) Values() url.Values {
	values := url.Values{}
	set := func(key, value string) {
		if value != "" {
			values.Set(key, value)
		}
	}
	set("q", q.Q)
	set("status", q.Status)
	set("source_id", q.SourceID)
	set("collection_id", q.CollectionID)
	set("availability", q.Availability)
	set("sort", q.Sort)
	set("author", q.Author)
	set("series", q.Series)
	set("series_group", q.SeriesGroup)
	set("series_language", q.SeriesLanguage)
	if q.SeriesAuthor != nil {
		values.Set("series_author", *q.SeriesAuthor)
	}
	if q.Rules != nil {
		if raw, err := json.Marshal(q.Rules); err == nil {
			values.Set("rules", string(raw))
		}
	}
	for _, v := range q.Languages {
		values.Add("language", v)
	}
	for _, v := range q.Formats {
		values.Add("format", v)
	}
	for _, v := range q.Genres {
		values.Add("genre", v)
	}
	if q.IncludeDeleted {
		values.Set("include_deleted", "true")
	}
	if q.HiddenCopies {
		values.Set("hidden_copies", "true")
	}
	if q.Favorite != nil {
		values.Set("favorite", strconv.FormatBool(*q.Favorite))
	}
	if q.IndexDeleted != nil {
		values.Set("index_deleted", strconv.FormatBool(*q.IndexDeleted))
	}
	return values
}
