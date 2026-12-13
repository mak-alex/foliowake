package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"math"
	"strings"
)

type mp4Box struct {
	kind       string
	start, end int64
}

func readMP4Box(file io.ReaderAt, start, end int64) (mp4Box, error) {
	var header [16]byte
	if end-start < 8 {
		return mp4Box{}, format.ErrMalformed
	}
	if _, err := file.ReadAt(header[:8], start); err != nil {
		return mp4Box{}, err
	}
	boxSize, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), int64(8)
	if boxSize == 1 {
		if end-start < 16 {
			return mp4Box{}, format.ErrMalformed
		}
		if _, err := file.ReadAt(header[8:], start+8); err != nil {
			return mp4Box{}, err
		}
		boxSize, headerSize = binary.BigEndian.Uint64(header[8:]), 16
	} else if boxSize == 0 {
		boxSize = uint64(end - start)
	}
	if boxSize < uint64(headerSize) || boxSize > uint64(end-start) {
		return mp4Box{}, format.ErrMalformed
	}
	return mp4Box{kind: string(header[4:8]), start: start + headerSize, end: start + int64(boxSize)}, nil
}

func inspectMP4(ctx context.Context, file io.ReaderAt, size, coverLimit int64) (audioDetails, error) {
	var ftyp, audio bool
	var media, tracks []mp4Box
	var details audioDetails
	budget := 4096
	var inspect func(int64, int64, string, int) error
	inspect = func(start, end int64, parent string, depth int) error {
		for start < end {
			if err := ctx.Err(); err != nil {
				return err
			}
			budget--
			if depth > 6 || budget < 0 {
				return fmt.Errorf("%w: структура M4B", format.ErrLimit)
			}
			box, err := readMP4Box(file, start, end)
			if err != nil {
				return err
			}
			kind, payload, next := box.kind, box.start, box.end
			switch kind {
			case "ftyp":
				ftyp = ftyp || parent == "" && next-payload >= 8
			case "mdat":
				if parent == "" && next > payload {
					media = append(media, box)
				}
			case "moov", "trak", "mdia", "udta":
				if kind == "trak" && parent == "moov" && depth == 1 {
					tracks = append(tracks, box)
				}
				if err := inspect(payload, next, kind, depth+1); err != nil {
					return err
				}
			case "meta":
				if (parent == "udta" || parent == "moov") && next-payload >= 4 {
					_ = inspect(payload+4, next, kind, depth+1)
				}
			case "ilst":
				if parent == "meta" {
					readMP4Tags(ctx, file, payload, next, coverLimit, &details)
				}
			case "hdlr":
				if parent == "mdia" && next-payload >= 12 {
					var handler [4]byte
					if _, err := file.ReadAt(handler[:], payload+8); err != nil {
						return err
					}
					audio = audio || string(handler[:]) == "soun"
				}
			case "mvhd":
				if parent == "moov" {
					header := make([]byte, min(next-payload, 32))
					if _, err := file.ReadAt(header, payload); err != nil {
						return err
					}
					details.durationMS = movieDuration(header)
				}
			case "chpl":
				if parent == "udta" && next-payload <= 68<<10 {
					raw := make([]byte, next-payload)
					if _, err := file.ReadAt(raw, payload); err != nil {
						return err
					}
					details.chapters = neroChapters(raw)
				}
			}
			start = next
		}
		return nil
	}
	if err := inspect(0, size, "", 0); err != nil {
		return audioDetails{}, err
	}
	if !ftyp || !audio || len(media) == 0 {
		return audioDetails{}, fmt.Errorf("%w: не найдена аудиодорожка M4B", format.ErrMalformed)
	}
	if details.durationMS > 0 && len(details.chapters) != 0 && details.chapters[len(details.chapters)-1].StartMS >= details.durationMS {
		details.chapters = nil
	}
	if len(details.chapters) == 0 {
		details.chapters = quickTimeChapters(ctx, file, tracks, media, details.durationMS)
	}
	return details, ctx.Err()
}

func readMP4Tags(ctx context.Context, file io.ReaderAt, start, end, coverLimit int64, details *audioDetails) {
	for i := 0; start < end && i < 256 && ctx.Err() == nil; i++ {
		item, err := readMP4Box(file, start, end)
		if err != nil {
			return
		}
		start = item.end
		switch item.kind {
		case "\xa9nam":
			if details.title == "" {
				_, _, raw := mp4MetadataValue(file, item, 4096)
				details.title = mp4Text(raw)
			}
		case "\xa9nrt", "----":
			if details.narrator == "" {
				namespace, name, raw := mp4MetadataValue(file, item, 4096)
				if item.kind == "\xa9nrt" || namespace == "com.apple.iTunes" &&
					(strings.EqualFold(name, "narrator") || strings.EqualFold(name, "reader")) {
					details.narrator = mp4Text(raw)
				}
			}
		case "covr":
			if len(details.cover) == 0 {
				_, _, details.cover = mp4MetadataValue(file, item, coverLimit)
			}
		}
	}
}

func mp4MetadataValue(file io.ReaderAt, item mp4Box, limit int64) (namespace, name string, data []byte) {
	for at, i := item.start, 0; at < item.end && i < 16; i++ {
		box, err := readMP4Box(file, at, item.end)
		if err != nil {
			break
		}
		at = box.end
		switch box.kind {
		case "mean", "name":
			if length := box.end - box.start - 4; length > 0 && length <= 256 {
				raw := make([]byte, length)
				if _, err := file.ReadAt(raw, box.start+4); err == nil {
					if box.kind == "mean" {
						namespace = string(raw)
					} else {
						name = string(raw)
					}
				}
			}
		case "data":
			if length := box.end - box.start - 8; len(data) == 0 && length > 0 && length <= limit {
				raw := make([]byte, length)
				if _, err := file.ReadAt(raw, box.start+8); err == nil {
					data = raw
				}
			}
		}
	}
	return namespace, name, data
}

func mp4Text(raw []byte) string {
	return strings.TrimSpace(strings.Trim(strings.ToValidUTF8(string(raw), "�"), "\x00"))
}

func movieDuration(raw []byte) int64 {
	var scale, value uint64
	if len(raw) >= 20 && raw[0] == 0 {
		scale, value = uint64(binary.BigEndian.Uint32(raw[12:16])), uint64(binary.BigEndian.Uint32(raw[16:20]))
	} else if len(raw) >= 32 && raw[0] == 1 {
		scale, value = uint64(binary.BigEndian.Uint32(raw[20:24])), binary.BigEndian.Uint64(raw[24:32])
	}
	if scale == 0 || value/scale > math.MaxInt32/1000 {
		return 0
	}
	return int64(value * 1000 / scale)
}

func neroChapters(raw []byte) []book.AudioChapter {
	if len(raw) < 5 || raw[0] > 1 {
		return nil
	}
	header := 4
	if raw[0] == 1 {
		header += 4
	}
	if len(raw) <= header {
		return nil
	}
	count := int(raw[header])
	raw = raw[header+1:]
	result := make([]book.AudioChapter, 0, count+1)
	for range count {
		if len(raw) < 9 || int(raw[8]) > len(raw)-9 {
			return nil
		}
		ms := binary.BigEndian.Uint64(raw) / 10_000
		end := 9 + int(raw[8])
		if ms > math.MaxInt32 || len(result) > 0 && int64(ms) <= result[len(result)-1].StartMS {
			return nil
		}
		title := strings.TrimSpace(strings.ToValidUTF8(string(raw[9:end]), "�"))
		if len(result) == 0 && ms > 0 {
			result = append(result, book.AudioChapter{})
		}
		result = append(result, book.AudioChapter{Title: title, StartMS: int64(ms)})
		raw = raw[end:]
	}
	return result
}
