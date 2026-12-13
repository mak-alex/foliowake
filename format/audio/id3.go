package audio

import (
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

type trackTags struct {
	title, album, artist string
	disc, number         int
}

func readTrackTags(file io.ReaderAt, size int64) trackTags {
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
	for at, frames := int64(10), 0; at+10 <= end && frames < 128; frames++ {
		if _, err := file.ReadAt(header[:], at); err != nil || header[0] == 0 {
			break
		}
		name := string(header[:4])
		size := int64(binary.BigEndian.Uint32(header[4:8]))
		if version == 4 {
			size = syncsafe(header[4:8])
		}
		at += 10
		if size <= 0 || size > end-at {
			break
		}
		if size <= 4096 && header[9] == 0 {
			switch name {
			case "TIT2", "TALB", "TPE2", "TRCK", "TPOS":
				raw := make([]byte, size)
				if _, err := file.ReadAt(raw, at); err != nil {
					return tags
				}
				text := id3Text(raw)
				switch name {
				case "TIT2":
					tags.title = text
				case "TALB":
					tags.album = text
				case "TPE2":
					tags.artist = text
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
	return tags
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
