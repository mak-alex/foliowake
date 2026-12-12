package service

import (
	"archive/zip"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	"libreshelf/source"
	"libreshelf/source/inpx"
)

type inpxPublication struct {
	rootKey   string
	revision  int64
	timestamp int64
}

func inpxPublicationRootKey(root string) string {
	// Старые публикации могли пропустить книги из-за другого пути к тому же корню.
	return source.StableKey("inpx-publication-v2", root)
}

func inpxPublishedCurrent(filename, rootKey string, revision int64) bool {
	info, err := os.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	index, err := os.Open(filename)
	if err != nil {
		return false
	}
	defer index.Close()
	publication, ok := readINPXPublication(index)
	return ok && publication.rootKey == rootKey && publication.revision == revision
}

func parseINPXStamp(stamp string) (string, int64, bool) {
	key, raw, ok := strings.Cut(stamp, ":")
	if !ok || len(key) != 32 {
		return "", 0, false
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", 0, false
	}
	revision, err := strconv.ParseInt(raw, 10, 64)
	return key, revision, err == nil && revision >= 0
}

func readINPXPublication(index *os.File) (inpxPublication, bool) {
	info, err := index.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return inpxPublication{}, false
	}
	archive, err := zip.NewReader(index, info.Size())
	if err != nil || archive.Comment != inpx.GeneratedComment {
		return inpxPublication{}, false
	}
	result := inpxPublication{timestamp: info.ModTime().Unix()}
	if entry, err := archive.Open(inpx.PublicationEntry); err == nil {
		stamp, err := io.ReadAll(io.LimitReader(entry, inpx.MaxPublicationBytes+1))
		_ = entry.Close()
		if err == nil && len(stamp) <= inpx.MaxPublicationBytes {
			if key, revision, ok := parseINPXStamp(string(stamp)); ok {
				result.rootKey, result.revision = key, revision
			}
		}
		return result, true
	}
	path := index.Name() + ".json"
	state, err := os.Lstat(path)
	if err != nil || !state.Mode().IsRegular() || state.Size() > 16384 {
		return result, true
	}
	last, err := os.ReadFile(path)
	var legacy struct {
		Root     string `json:"root"`
		Revision int64  `json:"revision"`
		Size     int64  `json:"size"`
		Modified int64  `json:"modified"`
	}
	if err == nil && json.Unmarshal(last, &legacy) == nil &&
		legacy.Size == info.Size() && legacy.Modified == info.ModTime().UnixNano() {
		result.rootKey, result.revision = source.StableKey(legacy.Root), legacy.Revision
	}
	return result, true
}
