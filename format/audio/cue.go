package audio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"math"
	"os"
	"path"
	"strconv"
	"strings"
)

type cueSheet struct {
	title    string
	paths    []string
	chapters []book.AudioChapter
}

func readCue(ctx context.Context, root *os.Root, filename string) (cueSheet, error) {
	var sheet cueSheet
	file, size, err := openFolderFile(root, filename)
	if err != nil {
		return sheet, err
	}
	defer file.Close()
	if size > 128<<10 {
		return sheet, fmt.Errorf("%w: размер CUE", format.ErrLimit)
	}
	lines := bufio.NewScanner(io.LimitReader(content.Reader{Context: ctx, Source: file}, size))
	references := make(map[string]bool)
	var track, pending bool
	var title string
	var line int
	for lines.Scan() {
		line++
		fields := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
		key, value := cueValue(fields)
		switch strings.ToUpper(key) {
		case "FILE":
			reference, kind := cueValue(value)
			reference = strings.ReplaceAll(reference, "\\", "/")
			if pending || !safeFolderPath(reference) || !strings.EqualFold(path.Ext(reference), ".mp3") ||
				(!strings.EqualFold(kind, "MP3") && !strings.EqualFold(kind, "WAVE")) {
				return cueSheet{}, fmt.Errorf("CUE: некорректный FILE в строке %d", line)
			}
			reference = path.Join(path.Dir(filename), reference)
			if references[strings.ToLower(reference)] || len(sheet.paths) >= maxFolderTracks {
				return cueSheet{}, fmt.Errorf("CUE: повторное объявление файла или предел дорожек в строке %d", line)
			}
			references[strings.ToLower(reference)] = true
			sheet.paths = append(sheet.paths, reference)
			track = false
		case "TRACK":
			number, kind := cueValue(value)
			n, err := strconv.Atoi(number)
			if pending || len(sheet.paths) == 0 || err != nil || n <= 0 || !strings.EqualFold(kind, "AUDIO") {
				return cueSheet{}, fmt.Errorf("CUE: некорректный TRACK в строке %d", line)
			}
			track, pending, title = true, true, ""
		case "TITLE":
			name := strings.TrimSpace(strings.Trim(value, "\""))
			if track {
				title = name
			} else {
				sheet.title = name
			}
		case "INDEX":
			number, timecode := cueValue(value)
			if number != "01" {
				continue
			}
			ms, validTime := cueStart(timecode)
			if !pending || !validTime || len(sheet.chapters) >= maxFolderTracks {
				return cueSheet{}, fmt.Errorf("CUE: некорректный INDEX 01 в строке %d", line)
			}
			index := len(sheet.paths) - 1
			if len(sheet.chapters) == 0 || sheet.chapters[len(sheet.chapters)-1].Track != index {
				if len(sheet.chapters) > 0 && sheet.chapters[len(sheet.chapters)-1].Track+1 != index || len(sheet.chapters) == 0 && index != 0 {
					return cueSheet{}, errors.New("CUE: у одного из файлов нет глав")
				}
				if ms > 0 {
					sheet.chapters = append(sheet.chapters, book.AudioChapter{Track: index})
				}
			} else if sheet.chapters[len(sheet.chapters)-1].StartMS >= ms {
				return cueSheet{}, fmt.Errorf("CUE: время глав должно возрастать, строка %d", line)
			}
			sheet.chapters = append(sheet.chapters, book.AudioChapter{Title: title, Track: index, StartMS: ms})
			pending = false
		}
	}
	if err := lines.Err(); err != nil {
		return cueSheet{}, err
	}
	if pending || len(sheet.chapters) == 0 || sheet.chapters[len(sheet.chapters)-1].Track != len(sheet.paths)-1 {
		return cueSheet{}, errors.New("CUE: каждой дорожке нужен INDEX 01")
	}
	return sheet, nil
}

func cueValue(raw string) (string, string) {
	if value, quoted := strings.CutPrefix(raw, "\""); quoted {
		name, tail, closed := strings.Cut(value, "\"")
		if !closed {
			return "", ""
		}
		return name, strings.TrimSpace(tail)
	}
	at := strings.IndexAny(raw, " \t")
	if at < 0 {
		return raw, ""
	}
	return raw[:at], strings.TrimSpace(raw[at:])
}

func cueStart(value string) (int64, bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return 0, false
	}
	var n [3]int64
	for i, part := range parts {
		v, err := strconv.ParseInt(part, 10, 32)
		if err != nil || v < 0 {
			return 0, false
		}
		n[i] = v
	}
	ms := (n[0]*60+n[1])*1000 + n[2]*1000/75
	return ms, n[1] < 60 && n[2] < 75 && ms <= math.MaxInt32
}
