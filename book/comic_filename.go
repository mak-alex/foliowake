package book

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var numberedComicIssue = regexp.MustCompile(`^([0-9]{1,16})(?:\.([0-9]{1,16}))?([\p{L}]{0,8})$`)

// ComicIssueKey возвращает естественный порядок номера, сохраняя исходное обозначение в метаданных.
func ComicIssueKey(number string, legacy float64) string {
	number = strings.TrimSpace(number)
	if number == "" && legacy > 0 {
		number = strconv.FormatFloat(legacy, 'f', -1, 64)
	}
	number = strings.TrimSpace(strings.TrimLeft(number, "#№"))
	m := numberedComicIssue.FindStringSubmatch(number)
	if m == nil {
		return ""
	}
	return strings.Repeat("0", 16-len(m[1])) + m[1] + "." + m[2] + strings.Repeat("0", 16-len(m[2])) + strings.ToLower(m[3])
}

const comicIssueToken = `[0-9]{1,6}(?:\.[0-9]{1,3})?\p{L}?`

var (
	comicMarkedIssue = regexp.MustCompile(`[#№]\s*(` + comicIssueToken + `)(?:$|[\s:_()\-–—])`)
	comicNamedIssue  = regexp.MustCompile(`^(.+?)[\s_\-–—]+(` + comicIssueToken + `)(?:\s+[:\-–—]\s*.+)?$`)
	comicIssueRange  = regexp.MustCompile(`^\s*[\-–—]\s*[0-9]`)
	comicNamedRange  = regexp.MustCompile(`^(.+?)[\s_\-–—]+` + comicIssueToken + `\s*[\-–—]\s*` + comicIssueToken + `(?:$|[\s:_()])`)
	comicVolume      = regexp.MustCompile(`(?i)(?:^|[\s_\-–—])(?:v|vol\.?|volume|том)[\s_.\-–—]*([0-9]{1,4})$`)
	comicFolderYear  = regexp.MustCompile(`^\([12][0-9]{3}\)\s+|\s+\([12][0-9]{3}\)$`)
	comicBareYear    = regexp.MustCompile(`^[12][0-9]{3}$`)
)

// InferComicFilename сохраняет исходное название и извлекает однозначные серию и номер из имени.
// Каталоги передаются от ближайшего к родительскому.
func InferComicFilename(title string, folders ...string) Metadata {
	metadata, _ := InspectComicFilename(title, nil, folders...)
	return metadata
}

const (
	ComicIssueRange     = "issue_range"
	ComicMultipleIssues = "multiple_issues"
	ComicVolumeConflict = "volume_conflict"
)

type ComicFilenameAmbiguity struct {
	Reason  string   `json:"reason"`
	Volumes []string `json:"volumes,omitempty"`
}

// InspectComicFilename сообщает, почему серия и номер не выведены из имени.
func InspectComicFilename(title string, aliases map[string]string, folders ...string) (Metadata, *ComicFilenameAmbiguity) {
	metadata := Metadata{Title: title}
	var prefix, number, tail string
	marks := strings.Count(title, "#") + strings.Count(title, "№")
	switch marks {
	case 0:
		if match := comicNamedRange.FindStringSubmatch(title); match != nil {
			series, volume := comicSeriesAndAliasedVolume(match[1], aliases)
			if matched, _, conflict := matchingComicFolder(series, volume != "", aliases, folders); matched != "" || len(conflict) > 0 ||
				(len(aliases) > 0 && aliases[ComicSeriesNameKey(series)] != "") {
				return metadata, &ComicFilenameAmbiguity{Reason: ComicIssueRange}
			}
		}
		match := comicNamedIssue.FindStringSubmatchIndex(title)
		if match == nil {
			return metadata, nil
		}
		prefix, number, tail = title[match[2]:match[3]], title[match[4]:match[5]], title[match[5]:]
		if comicBareYear.MatchString(number) {
			return metadata, nil
		}
	case 1:
		match := comicMarkedIssue.FindStringSubmatchIndex(title)
		if match == nil {
			return metadata, nil
		}
		prefix, number, tail = title[:match[0]], title[match[2]:match[3]], title[match[3]:]
	default:
		if len(comicMarkedIssue.FindAllStringIndex(title, 2)) == 2 {
			return metadata, &ComicFilenameAmbiguity{Reason: ComicMultipleIssues}
		}
		return metadata, nil
	}
	if comicIssueRange.MatchString(tail) {
		return metadata, &ComicFilenameAmbiguity{Reason: ComicIssueRange}
	}
	series, volume := comicSeriesAndAliasedVolume(prefix, aliases)
	canonical := ""
	if len(aliases) > 0 {
		canonical = aliases[ComicSeriesNameKey(series)]
	}
	folderSeries, folderVolume, conflict := matchingComicFolder(series, volume != "", aliases, folders)
	if len(conflict) > 0 {
		return metadata, &ComicFilenameAmbiguity{Reason: ComicVolumeConflict, Volumes: conflict}
	}
	if folderSeries != "" {
		series = folderSeries
		if volume != "" && folderVolume != "" && volume != folderVolume {
			return metadata, &ComicFilenameAmbiguity{Reason: ComicVolumeConflict, Volumes: []string{volume, folderVolume}}
		}
		if volume == "" {
			volume = folderVolume
		}
	} else if marks == 0 && canonical == "" {
		return metadata, nil
	}
	if canonical != "" {
		series = canonical
	}
	if !strings.ContainsFunc(series, unicode.IsLetter) {
		return metadata, nil
	}
	metadata.Series, metadata.SeriesVolume = series, volume
	metadata.SeriesNumber, metadata.SeriesIndex = number, ComicIssueIndex(number)
	return metadata, nil
}

func comicSeriesAndVolume(name string) (string, string) {
	name = strings.Trim(name, " _:-–—")
	match := comicVolume.FindStringSubmatchIndex(name)
	if match == nil {
		return name, ""
	}
	volume, _ := NormalizeSeriesVolume(name[match[2]:match[3]])
	return strings.Trim(name[:match[0]], " _:-–—"), volume
}

func comicSeriesAndAliasedVolume(name string, aliases map[string]string) (string, string) {
	if len(aliases) > 0 && aliases[ComicSeriesNameKey(name)] != "" {
		return strings.Trim(name, " _:-–—"), ""
	}
	return comicSeriesAndVolume(name)
}

func matchingComicFolder(prefix string, explicitVolume bool, aliases map[string]string, folders []string) (string, string, []string) {
	if len(folders) == 0 {
		return "", "", nil
	}
	leaf, volume := comicSeriesAndAliasedVolume(folders[0], aliases)
	var parent, parentVolume string
	if len(folders) > 1 {
		parent, parentVolume = comicSeriesAndAliasedVolume(folders[1], aliases)
	}
	canonicalKey := func(name string) string {
		key := ComicSeriesNameKey(name)
		if name := aliases[key]; name != "" {
			return ComicSeriesNameKey(name)
		}
		return key
	}
	key := canonicalKey(prefix)
	matches := func(name string) bool {
		return key != "" && (key == canonicalKey(name) || key == canonicalKey(comicFolderYear.ReplaceAllString(name, "")))
	}
	if leaf == "" && volume != "" {
		if parentVolume != "" && parentVolume != volume {
			if ComicSeriesNameKey(parent) != "" && (key == "" || matches(parent)) {
				return "", "", []string{volume, parentVolume}
			}
			return "", "", nil
		}
		leaf, parent = parent, ""
	}
	leafKey := ComicSeriesNameKey(leaf)
	if leafKey != "" && (matches(leaf) || key == "" && (volume != "" || explicitVolume || aliases[leafKey] != "")) {
		if canonical := aliases[leafKey]; canonical != "" {
			leaf = canonical
		}
		return leaf, volume, nil
	}
	if ComicSeriesNameKey(parent) != "" && ComicSeriesNameKey(leaf) != "" {
		series := parent + " — " + leaf
		if matches(series) {
			if volume != "" && parentVolume != "" && volume != parentVolume {
				return "", "", []string{volume, parentVolume}
			}
			if volume == "" {
				volume = parentVolume
			}
			if canonical := aliases[ComicSeriesNameKey(series)]; canonical != "" {
				series = canonical
			}
			return series, volume, nil
		}
	}
	return "", "", nil
}

// ComicSeriesNameKey выравнивает регистр и разделители, сохраняя границы слов полного названия.
func ComicSeriesNameKey(name string) string {
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, norm.NFC.String(name))
	return strings.Join(strings.Fields(normalized), " ")
}
