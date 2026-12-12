package book

import (
	"regexp"
	"strings"
	"unicode"
)

const comicIssueToken = `[0-9]{1,6}(?:\.[0-9]{1,3})?\p{L}?`

var (
	comicMarkedIssue = regexp.MustCompile(`[#№]\s*(` + comicIssueToken + `)(?:$|[\s:_()\-–—])`)
	comicNamedIssue  = regexp.MustCompile(`^(.+?)[\s_\-–—]+(` + comicIssueToken + `)(?:\s+[:\-–—]\s*.+)?$`)
	comicIssueRange  = regexp.MustCompile(`^\s*[\-–—]\s*[0-9]`)
	comicVolume      = regexp.MustCompile(`(?i)(?:^|[\s_\-–—])(?:v|vol\.?|volume|том)[\s_.\-–—]*([0-9]{1,4})$`)
	comicFolderYear  = regexp.MustCompile(`^\([12][0-9]{3}\)\s+|\s+\([12][0-9]{3}\)$`)
	comicBareYear    = regexp.MustCompile(`^[12][0-9]{3}$`)
)

// InferComicFilename сохраняет исходное название и извлекает однозначные серию и номер из имени.
// Каталоги передаются от ближайшего к родительскому.
func InferComicFilename(title string, folders ...string) Metadata {
	metadata := Metadata{Title: title}
	var prefix, number, tail string
	marks := strings.Count(title, "#") + strings.Count(title, "№")
	switch marks {
	case 0:
		match := comicNamedIssue.FindStringSubmatchIndex(title)
		if match == nil {
			return metadata
		}
		prefix, number, tail = title[match[2]:match[3]], title[match[4]:match[5]], title[match[5]:]
		if comicBareYear.MatchString(number) {
			return metadata
		}
	case 1:
		match := comicMarkedIssue.FindStringSubmatchIndex(title)
		if match == nil {
			return metadata
		}
		prefix, number, tail = title[:match[0]], title[match[2]:match[3]], title[match[3]:]
	default:
		return metadata
	}
	if comicIssueRange.MatchString(tail) {
		return metadata
	}
	series, volume := comicSeriesAndVolume(prefix)
	folderSeries, folderVolume := matchingComicFolder(series, volume != "", folders)
	if folderSeries != "" {
		series = folderSeries
		if volume != "" && folderVolume != "" && volume != folderVolume {
			return metadata
		}
		if volume == "" {
			volume = folderVolume
		}
	} else if marks == 0 {
		return metadata
	}
	if !strings.ContainsFunc(series, unicode.IsLetter) {
		return metadata
	}
	metadata.Series, metadata.SeriesVolume = series, volume
	metadata.SeriesNumber, metadata.SeriesIndex = number, ComicIssueIndex(number)
	return metadata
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

func matchingComicFolder(prefix string, explicitVolume bool, folders []string) (string, string) {
	if len(folders) == 0 {
		return "", ""
	}
	leaf, volume := comicSeriesAndVolume(folders[0])
	var parent, parentVolume string
	if len(folders) > 1 {
		parent, parentVolume = comicSeriesAndVolume(folders[1])
	}
	if leaf == "" && volume != "" {
		if parentVolume != "" && parentVolume != volume {
			return "", ""
		}
		leaf, parent = parent, ""
	}
	key := comicNameKey(prefix)
	matches := func(name string) bool {
		return key != "" && (key == comicNameKey(name) || key == comicNameKey(comicFolderYear.ReplaceAllString(name, "")))
	}
	if comicNameKey(leaf) != "" && (matches(leaf) || key == "" && (volume != "" || explicitVolume)) {
		return leaf, volume
	}
	if comicNameKey(parent) != "" && comicNameKey(leaf) != "" {
		series := parent + " — " + leaf
		if matches(series) {
			if volume != "" && parentVolume != "" && volume != parentVolume {
				return "", ""
			}
			if volume == "" {
				volume = parentVolume
			}
			return series, volume
		}
	}
	return "", ""
}

func comicNameKey(name string) string {
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, name)
	return strings.Join(strings.Fields(normalized), " ")
}
