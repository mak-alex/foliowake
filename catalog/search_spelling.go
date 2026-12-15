package catalog

import (
	"slices"
	"strings"

	"libreshelf/book"
)

const metadataSearchFields = `{title author_text series} : `

func prepareBookSearch(q *Query, aliasRules map[string][]book.ComicSeriesAlias) (issueSearch bool, exact, prefix string) {
	issue, issueSearch := book.ParseComicIssueSearch(q.Q)
	if len(aliasRules) > 0 && q.Q != "" {
		key := issue.Series
		if !issueSearch {
			key = book.ComicSeriesNameKey(q.Q)
		}
		q.comicAliasMatches = confirmedComicMatches(aliasRules, key, false)
		q.comicLiteralAliasMatches = confirmedComicMatches(aliasRules, issue.LiteralSeries, true)
	}
	if !issueSearch && len(q.comicAliasMatches) == 0 && strings.TrimSpace(q.Q) != "" {
		q.metadataMatch, exact, prefix = metadataSearchMatch(q.Q)
	}
	return issueSearch, exact, prefix
}

func metadataSearchMatch(query string) (all, exact, prefix string) {
	if len(query) > 2048 {
		query = query[:2048]
	}
	words := book.SearchWords(query)
	words = words[:min(len(words), 20)]
	if len(words) == 0 {
		return "", "", ""
	}
	strict := metadataPrefixTokens(words)
	normal := strings.Join(strict, " AND ")
	branches := []string{normal}
	if alternate := book.SearchKeyboardVariant(query); alternate != "" {
		keys := book.SearchWords(alternate)
		if len(keys) != 0 {
			branches = append(branches, metadataSearchFields+"("+strings.Join(metadataPrefixTokens(keys[:min(len(keys), 20)]), " AND ")+")")
		}
	}
	for _, i := range book.SearchEditPositions(words) {
		changes := book.SearchWordEdits(words[i])
		for j := range changes {
			changes[j] = `"` + changes[j] + `"`
		}
		parts := slices.Clone(strict)
		parts[i] = "(" + strings.Join(changes, " OR ") + ")"
		branches = append(branches, metadataSearchFields+"("+strings.Join(parts, " AND ")+")")
	}
	if len(branches) > 1 {
		prefix = metadataSearchFields + "(" + normal + ")"
	}
	return strings.Join(branches, " OR "), metadataSearchFields + `"` + strings.Join(words, " ") + `"`, prefix
}

func metadataPrefixTokens(words []string) []string {
	out := make([]string, 0, len(words))
	for _, word := range words {
		forms := []string{word}
		runes := []rune(word)
		for i, letter := range runes {
			if len(forms) == 16 {
				break
			}
			if letter != 'е' && letter != 'ё' {
				continue
			}
			other := 'ё'
			if letter == 'ё' {
				other = 'е'
			}
			for _, form := range forms {
				changed := []rune(form)
				changed[i] = other
				forms = append(forms, string(changed))
			}
		}
		for i := range forms {
			forms[i] = `"` + forms[i] + `"*`
		}
		out = append(out, "("+strings.Join(forms, " OR ")+")")
	}
	return out
}
