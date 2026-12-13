package audio

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"io"
	"libreshelf/book"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

type trackTags struct {
	title, album, artist string
	disc, number         int
	narrator             string
	cover                []byte
	frontCover           bool
	chapters             []book.AudioChapter
}

func readTrackTags(file io.ReaderAt, size, coverLimit int64) trackTags {
	tags := trackTags{number: -1}
	var header [10]byte
	if _, err := file.ReadAt(header[:], 0); err != nil || string(header[:3]) != "ID3" ||
		(header[3] != 3 && header[3] != 4) || header[5]&0xc0 != 0 {
		return tags
	}
	length := syncsafe(header[6:])
	if length < 0 || length > size-10 {
		return tags
	}
	version, end := header[3], int64(10)+length
	var order []string
	chapters := make(map[string]book.AudioChapter)
	for at, frames := int64(10), 0; at+10 <= end && frames < 256; frames++ {
		if _, err := file.ReadAt(header[:], at); err != nil || header[0] == 0 {
			break
		}
		name := string(header[:4])
		size := id3FrameSize(header[4:8], version)
		at += 10
		if size <= 0 || size > end-at {
			break
		}
		if header[9] == 0 {
			switch {
			case name == "APIC" && coverLimit > 0 && !tags.frontCover && size <= coverLimit+4096:
				raw := make([]byte, size)
				if _, err := file.ReadAt(raw, at); err != nil {
					break
				}
				picture, front := id3Picture(raw)
				if len(picture) > 0 && int64(len(picture)) <= coverLimit && (front || len(tags.cover) == 0) {
					tags.cover, tags.frontCover = picture, front
				}
			case (name == "CHAP" || name == "CTOC") && size <= 16<<10:
				raw := make([]byte, size)
				if _, err := file.ReadAt(raw, at); err != nil {
					break
				}
				if name == "CHAP" {
					if id, chapter, ok := id3Chapter(raw, version); ok {
						chapters[id] = chapter
					}
				} else if len(order) == 0 {
					order = id3ChapterOrder(raw)
				}
			case size <= 4096 && (name == "TIT2" || name == "TALB" || name == "TPE2" || name == "TRCK" || name == "TPOS" || name == "TXXX"):
				raw := make([]byte, size)
				if _, err := file.ReadAt(raw, at); err != nil {
					break
				}
				text := id3Text(raw)
				switch name {
				case "TIT2":
					tags.title = text
				case "TALB":
					tags.album = text
				case "TPE2":
					tags.artist = text
				case "TXXX":
					if strings.EqualFold(text, "narrator") || strings.EqualFold(text, "reader") {
						if tail := id3AfterText(raw[1:], raw[0]); len(tail) > 0 {
							tags.narrator = id3Text(append([]byte{raw[0]}, tail...))
						}
					}
				case "TRCK", "TPOS":
					number, _, _ := strings.Cut(text, "/")
					n, err := strconv.Atoi(strings.TrimSpace(number))
					if err == nil && n >= 0 && n <= 100_000 {
						if name == "TRCK" {
							tags.number = n
						} else if n > 0 {
							tags.disc = n
						}
					}
				}
			}
		}
		at += size
	}
	tags.chapters = id3Chapters(chapters, order)
	return tags
}

func id3FrameSize(raw []byte, version byte) int64 {
	if version == 4 {
		return syncsafe(raw)
	}
	return int64(binary.BigEndian.Uint32(raw))
}

func id3Chapter(raw []byte, version byte) (string, book.AudioChapter, bool) {
	id, frames, found := bytes.Cut(raw, []byte{0})
	if !found || len(id) == 0 || len(frames) < 16 {
		return "", book.AudioChapter{}, false
	}
	start, end := binary.BigEndian.Uint32(frames[:4]), binary.BigEndian.Uint32(frames[4:8])
	if start > math.MaxInt32 || end != math.MaxUint32 && end <= start {
		return "", book.AudioChapter{}, false
	}
	chapter := book.AudioChapter{StartMS: int64(start)}
	for frames = frames[16:]; len(frames) >= 10; {
		size := id3FrameSize(frames[4:8], version)
		if size <= 0 || size > int64(len(frames)-10) {
			break
		}
		if string(frames[:4]) == "TIT2" && frames[9] == 0 {
			chapter.Title = id3Text(frames[10 : 10+size])
			break
		}
		frames = frames[10+size:]
	}
	return string(id), chapter, true
}

func id3ChapterOrder(raw []byte) []string {
	_, rest, found := bytes.Cut(raw, []byte{0})
	if !found || len(rest) < 2 || rest[0]&3 != 3 {
		return nil
	}
	var order []string
	count := rest[1]
	rest = rest[2:]
	for range count {
		name, tail, ok := bytes.Cut(rest, []byte{0})
		if !ok || len(name) == 0 {
			return nil
		}
		order, rest = append(order, string(name)), tail
	}
	return order
}

func id3Chapters(parts map[string]book.AudioChapter, order []string) []book.AudioChapter {
	if len(parts) == 0 {
		return nil
	}
	result := make([]book.AudioChapter, 0, len(parts))
	for _, id := range order {
		chapter, ok := parts[id]
		if !ok || len(result) > 0 && chapter.StartMS <= result[len(result)-1].StartMS {
			result = result[:0]
			break
		}
		result = append(result, chapter)
	}
	if len(result) == 0 {
		for _, chapter := range parts {
			result = append(result, chapter)
		}
		slices.SortFunc(result, func(a, b book.AudioChapter) int {
			if n := cmp.Compare(a.StartMS, b.StartMS); n != 0 {
				return n
			}
			return strings.Compare(a.Title, b.Title)
		})
		result = slices.CompactFunc(result, func(a, b book.AudioChapter) bool { return a.StartMS == b.StartMS })
	}
	if result[0].StartMS > 0 {
		result = append([]book.AudioChapter{{}}, result...)
	}
	return result
}

func id3Picture(raw []byte) ([]byte, bool) {
	_, data, ok := bytes.Cut(raw[1:], []byte{0})
	if !ok || len(data) == 0 {
		return nil, false
	}
	return id3AfterText(data[1:], raw[0]), data[0] == 3
}

func id3AfterText(data []byte, encoding byte) []byte {
	if encoding == 1 || encoding == 2 {
		for i := 0; i+1 < len(data); i += 2 {
			if data[i] == 0 && data[i+1] == 0 {
				return data[i+2:]
			}
		}
		return nil
	}
	_, tail, _ := bytes.Cut(data, []byte{0})
	return tail
}

func syncsafe(bytes []byte) int64 {
	var size int64
	for _, digit := range bytes {
		if digit > 127 {
			return -1
		}
		size = size*128 + int64(digit)
	}
	return size
}

func id3Text(raw []byte) string {
	data := raw[1:]
	var value string
	switch raw[0] {
	case 0:
		runes := make([]rune, len(data))
		for i, b := range data {
			runes[i] = rune(b)
		}
		value = string(runes)
	case 1, 2:
		var order binary.ByteOrder = binary.BigEndian
		if raw[0] == 1 && len(data) >= 2 {
			switch binary.BigEndian.Uint16(data[:2]) {
			case 0xfffe:
				order = binary.LittleEndian
			case 0xfeff:
			default:
				return ""
			}
			data = data[2:]
		}
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = order.Uint16(data[2*i:])
		}
		value = string(utf16.Decode(units))
	case 3:
		value = strings.ToValidUTF8(string(data), "�")
	}
	text, _, _ := strings.Cut(value, "\x00")
	return strings.TrimSpace(text)
}
