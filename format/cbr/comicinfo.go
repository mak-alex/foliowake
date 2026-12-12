package cbr

import (
	"context"
	"encoding/xml"
	"path"
	"slices"
	"strconv"
	"strings"

	"libreshelf/book"
	"libreshelf/format"
)

const maxComicInfoBytes = 256 << 10

type comicInfo struct {
	XMLName     xml.Name `xml:"ComicInfo"`
	Title       string   `xml:"Title"`
	Series      string   `xml:"Series"`
	Volume      string   `xml:"Volume"`
	Number      string   `xml:"Number"`
	Summary     string   `xml:"Summary"`
	Writer      string   `xml:"Writer"`
	Penciller   string   `xml:"Penciller"`
	Inker       string   `xml:"Inker"`
	Colorist    string   `xml:"Colorist"`
	CoverArtist string   `xml:"CoverArtist"`
	Letterer    string   `xml:"Letterer"`
	Editor      string   `xml:"Editor"`
	Publisher   string   `xml:"Publisher"`
	Language    string   `xml:"LanguageISO"`
	Genre       string   `xml:"Genre"`
	Pages       []struct {
		Image string `xml:"Image,attr"`
		Type  string `xml:"Type,attr"`
	} `xml:"Pages>Page"`
}

func isComicInfo(name string) bool {
	return !strings.HasPrefix(name, "__MACOSX/") && strings.EqualFold(path.Base(name), "comicinfo.xml")
}

func (a *archive) registerInfo(entry pageEntry) {
	depth := strings.Count(entry.name, "/")
	if a.info == nil || depth < strings.Count(a.info.name, "/") || depth == strings.Count(a.info.name, "/") && entry.name < a.info.name {
		a.info = &entry
	}
}

func (a *archive) readInfo(ctx context.Context, options format.Options) comicInfo {
	if a.info != nil {
		data, err := a.readMember(ctx, *a.info, min(options.MaxResourceBytes, maxComicInfoBytes))
		var info comicInfo
		if err == nil && xml.Unmarshal(data, &info) == nil {
			return info
		}
	}
	return comicInfo{}
}

func (c comicInfo) metadata() book.Metadata {
	volume, _ := book.NormalizeSeriesVolume(c.Volume)
	m := book.Metadata{
		Title: strings.TrimSpace(c.Title), Series: strings.TrimSpace(c.Series), SeriesNumber: strings.TrimSpace(c.Number),
		SeriesVolume: volume,
		Description:  strings.TrimSpace(c.Summary), Language: strings.TrimSpace(c.Language), Publisher: strings.TrimSpace(c.Publisher),
		Authors: commaValues(c.Writer, c.Penciller, c.Inker, c.Colorist, c.CoverArtist, c.Letterer, c.Editor), Genres: commaValues(c.Genre),
	}
	m.SeriesIndex = book.ComicIssueIndex(m.SeriesNumber)
	return m
}

func commaValues(fields ...string) []string {
	var values []string
	seen := make(map[string]bool)
	for _, field := range fields {
		for value := range strings.SplitSeq(field, ",") {
			if value = strings.TrimSpace(value); value != "" && !seen[value] {
				seen[value] = true
				values = append(values, value)
			}
		}
	}
	return values
}

func (a *archive) cover(ctx context.Context, info comicInfo, options format.Options) book.Resource {
	selected := -1
	for _, page := range info.Pages {
		index, err := strconv.Atoi(strings.TrimSpace(page.Image))
		if err != nil || index < 0 || index >= len(a.pages) || !slices.Contains(strings.Fields(page.Type), "FrontCover") {
			continue
		}
		selected = index
		if cover, err := a.image(ctx, a.pages[index], options); err == nil {
			return cover
		}
		break
	}
	remaining := options.MaxFileBytes
	for index, page := range a.pages {
		if ctx.Err() != nil || page.readCost > remaining {
			break
		}
		if index == selected {
			continue
		}
		remaining -= page.readCost
		if cover, err := a.image(ctx, page, options); err == nil {
			return cover
		}
	}
	return book.Resource{}
}
