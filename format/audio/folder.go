package audio

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const maxFolderTracks = 1000

type FolderTrack struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Disc   int    `json:"disc"`
	Number int    `json:"number"`
	Size   int64  `json:"size"`
	digest [sha256.Size]byte
}

type FolderPlan struct {
	Title        string              `json:"title"`
	Order        string              `json:"order"`
	Tracks       []FolderTrack       `json:"tracks"`
	Chapters     []book.AudioChapter `json:"chapters,omitempty"`
	Confirmation string              `json:"confirmation"`
}

var (
	discFolder   = regexp.MustCompile(`(?i)^(?:disc|disk|cd|part|диск|часть)[ ._-]*([0-9]{1,4})$`)
	romanChapter = regexp.MustCompile(`(?i)(глава|часть|chapter|part)([ ._-]+)([ivxlcdm]+)([ ._-]|$)`)
	validRoman   = regexp.MustCompile(`^M{0,3}(CM|CD|D?C{0,3})(XC|XL|L?X{0,3})(IX|IV|V?I{0,3})$`)
)

// PlanFolder проверяет выбранную папку и фиксирует порядок и байты каждой дорожки.
func PlanFolder(ctx context.Context, root *os.Root, name, playlist string, maxBytes int64) (FolderPlan, error) {
	var plan FolderPlan
	var paths []string
	var cue cueSheet
	var err error
	if strings.EqualFold(filepath.Ext(playlist), ".cue") {
		cue, err = readCue(ctx, root, filepath.ToSlash(playlist))
		paths = cue.paths
		plan.Chapters = cue.chapters
		plan.Order = "cue"
	} else {
		paths, err = folderPaths(ctx, root, playlist)
		plan.Order = "playlist"
	}
	if err != nil {
		return plan, err
	}
	if len(paths) == 0 {
		return plan, errors.New("в выбранной папке нет MP3")
	}
	if playlist == "" {
		slices.Sort(paths)
	}
	remaining := maxBytes
	var album, artist string
	var cueTracks []book.AudioTrack
	for _, filename := range paths {
		if err := ctx.Err(); err != nil {
			return FolderPlan{}, err
		}
		file, size, err := openFolderFile(root, filename)
		if err != nil {
			return FolderPlan{}, err
		}
		track := FolderTrack{Path: filename, Size: size, Title: content.FileTitle(filename)}
		remaining -= size
		if size <= 0 || remaining < 0 {
			file.Close()
			return FolderPlan{}, fmt.Errorf("%w: размер аудиокниги", format.ErrLimit)
		}
		tags := readTrackTags(file, size, 0)
		start := mp3Start(file, size)
		if start < 0 {
			file.Close()
			return FolderPlan{}, fmt.Errorf("%w: %s", format.ErrMalformed, filename)
		}
		if plan.Order == "cue" {
			cueTracks = append(cueTracks, book.AudioTrack{DurationMS: mp3Duration(ctx, file, start, size)})
		}
		hash := sha256.New()
		copied, err := io.Copy(hash, io.LimitReader(content.Reader{Context: ctx, Source: file}, size+1))
		closeErr := file.Close()
		if err = errors.Join(err, closeErr); err != nil {
			return FolderPlan{}, err
		}
		if copied != size {
			return FolderPlan{}, fmt.Errorf("дорожка изменилась при чтении: %s", filename)
		}
		if playlist == "" &&
			(album != "" && tags.album != "" && !strings.EqualFold(album, tags.album) ||
				artist != "" && tags.artist != "" && !strings.EqualFold(artist, tags.artist)) {
			return FolderPlan{}, errors.New("в папке разные альбомы или авторы альбомов. Выберите папку издания или локальный плейлист")
		}
		if album == "" {
			album = tags.album
		}
		if artist == "" {
			artist = tags.artist
		}
		if tags.title != "" {
			track.Title = tags.title
		}
		track.Disc, track.Number = tags.disc, tags.number
		if track.Disc == 0 {
			track.Disc = discNumber(path.Dir(filename))
		}
		hash.Sum(track.digest[:0])
		plan.Tracks = append(plan.Tracks, track)
	}
	if plan.Order == "cue" && !validAlbumChapters(plan.Chapters, cueTracks) {
		return FolderPlan{}, errors.New("в CUE есть глава за пределами дорожки")
	}
	if playlist == "" {
		plan.Order = "filename"
		if reliableTrackNumbers(plan.Tracks) {
			plan.Order = "tags"
		}
		slices.SortStableFunc(plan.Tracks, func(a, b FolderTrack) int {
			if n := cmp.Compare(a.Disc, b.Disc); n != 0 {
				return n
			}
			if plan.Order == "tags" {
				return cmp.Compare(a.Number, b.Number)
			}
			if n := content.CompareNaturalNames(chapterSortName(a.Path), chapterSortName(b.Path)); n != 0 {
				return n
			}
			return strings.Compare(a.Path, b.Path)
		})
	}
	plan.Title = strings.TrimSpace(name)
	if plan.Title == "" {
		plan.Title = cue.title
	}
	if plan.Title == "" && playlist == "" {
		plan.Title = album
	}
	if plan.Title == "" {
		plan.Title = filepath.Base(root.Name())
	}
	wire, err := json.Marshal(plan)
	if err != nil {
		return FolderPlan{}, err
	}
	hash := sha256.New()
	hash.Write(wire)
	for _, track := range plan.Tracks {
		hash.Write(track.digest[:])
	}
	plan.Confirmation = fmt.Sprintf("%x", hash.Sum(nil))
	return plan, nil
}

func safeFolderPath(name string) bool {
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(filepath.FromSlash(name)) &&
		!strings.ContainsAny(name, "\\\r\n\x00")
}

func openFolderFile(root *os.Root, filename string) (*os.File, int64, error) {
	if !safeFolderPath(filename) {
		return nil, 0, errors.New("в плейлисте нужен относительный путь внутри папки")
	}
	local := filepath.FromSlash(filename)
	for dir := filepath.Dir(local); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, 0, fmt.Errorf("подпапка дорожки недоступна: %s", filename)
		}
	}
	info, err := root.Lstat(local)
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("требуется обычный файл в папке: %s", filename)
	}
	file, err := root.Open(local)
	if err != nil {
		return nil, 0, err
	}
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		file.Close()
		return nil, 0, fmt.Errorf("файл изменился при открытии: %s", filename)
	}
	return file, actual.Size(), nil
}

func folderPaths(ctx context.Context, root *os.Root, playlist string) ([]string, error) {
	var paths []string
	add := func(name string) error {
		if !safeFolderPath(name) || !strings.EqualFold(path.Ext(name), ".mp3") {
			return fmt.Errorf("ожидался локальный MP3: %s", name)
		}
		if len(paths) >= maxFolderTracks {
			return fmt.Errorf("%w: число дорожек", format.ErrLimit)
		}
		paths = append(paths, name)
		return nil
	}
	if playlist != "" {
		names := make(map[string]bool)
		playlist = filepath.ToSlash(playlist)
		ext := strings.ToLower(path.Ext(playlist))
		if ext != ".m3u" && ext != ".m3u8" {
			return nil, errors.New("укажите локальный плейлист M3U или M3U8")
		}
		file, size, err := openFolderFile(root, playlist)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if size > 128<<10 {
			return nil, fmt.Errorf("%w: размер плейлиста", format.ErrLimit)
		}
		lines := bufio.NewScanner(io.LimitReader(content.Reader{Context: ctx, Source: file}, size))
		for lines.Scan() {
			reference := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
			if reference == "" || strings.HasPrefix(reference, "#") {
				continue
			}
			reference = strings.ReplaceAll(reference, "\\", "/")
			if !safeFolderPath(reference) {
				return nil, errors.New("плейлист ссылается за пределы папки")
			}
			name := path.Join(path.Dir(playlist), reference)
			if names[strings.ToLower(name)] {
				return nil, fmt.Errorf("дорожка повторяется в плейлисте: %s", name)
			}
			names[strings.ToLower(name)] = true
			if err := add(name); err != nil {
				return nil, err
			}
		}
		return paths, lines.Err()
	}
	visited := 0
	var readDirectory func(string) error
	readDirectory = func(dir string) error {
		file, err := root.Open(filepath.FromSlash(dir))
		if err != nil {
			return err
		}
		defer file.Close()
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, err := file.ReadDir(128)
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, entry := range entries {
				visited++
				if visited > 20_000 {
					return fmt.Errorf("%w: число файлов в папке", format.ErrLimit)
				}
				name := path.Join(dir, entry.Name())
				if dir == "." && entry.IsDir() && discNumber(name) > 0 {
					if err := readDirectory(name); err != nil {
						return err
					}
				} else if entry.Type().IsRegular() && strings.EqualFold(path.Ext(name), ".mp3") {
					if err := add(name); err != nil {
						return err
					}
				}
			}
		}
	}
	err := readDirectory(".")
	return paths, err
}

func discNumber(dir string) int {
	match := discFolder.FindStringSubmatch(dir)
	if len(match) == 0 {
		return 0
	}
	number, _ := strconv.Atoi(match[1])
	return number
}

func reliableTrackNumbers(tracks []FolderTrack) bool {
	seen := make(map[[2]int]bool, len(tracks))
	for _, track := range tracks {
		key := [2]int{track.Disc, track.Number}
		if track.Number < 0 || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func chapterSortName(value string) string {
	return romanChapter.ReplaceAllStringFunc(strings.ToLower(value), func(part string) string {
		match := romanChapter.FindStringSubmatch(part)
		roman := strings.ToUpper(match[3])
		if !validRoman.MatchString(roman) {
			return part
		}
		weights := map[byte]int{'I': 1, 'V': 5, 'X': 10, 'L': 50, 'C': 100, 'D': 500, 'M': 1000}
		total, largest := 0, 0
		for i := len(roman) - 1; i >= 0; i-- {
			n := weights[roman[i]]
			if n < largest {
				total -= n
			} else {
				total += n
				largest = n
			}
		}
		return match[1] + match[2] + strconv.Itoa(total) + match[4]
	})
}
