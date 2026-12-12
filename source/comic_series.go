package source

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"libreshelf/book"
)

// ComicSeriesGroup различает тома, издания и одноимённые серии в разных папках.
func ComicSeriesGroup(m book.Metadata, sourceID string, location Locator) string {
	if m.Series == "" {
		return ""
	}
	var container, member string
	switch {
	case location.Archive != "":
		container = filepath.Dir(location.Archive)
		// В хранилище импорта внутренние папки образованы именами авторов выпуска.
		if sourceID != "managed-books" && !strings.HasPrefix(sourceID, "managed-books-") {
			member = path.Dir(location.Member)
			if member == "." {
				member = ""
			}
		}
	case location.Path != "":
		container = filepath.Dir(location.Path)
	case location.URL != "":
		if u, err := url.Parse(location.URL); err == nil {
			container = u.Host + path.Dir(u.Path)
		}
	}
	volume, _ := book.NormalizeSeriesVolume(m.SeriesVolume)
	return StableKey("comic-series", sourceID, container, member, m.Series, volume, m.Language, m.Publisher)
}
