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

func inspectMP4(ctx context.Context, file io.ReaderAt, size int64) (int64, []book.AudioChapter, error) {
	var ftyp, audio, data bool
	var duration int64
	var chapters []book.AudioChapter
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
			var header [16]byte
			if end-start < 8 {
				return format.ErrMalformed
			}
			if _, err := file.ReadAt(header[:8], start); err != nil {
				return err
			}
			boxSize, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), int64(8)
			if boxSize == 1 {
				if end-start < 16 {
					return format.ErrMalformed
				}
				if _, err := file.ReadAt(header[8:], start+8); err != nil {
					return err
				}
				boxSize, headerSize = binary.BigEndian.Uint64(header[8:]), 16
			} else if boxSize == 0 {
				boxSize = uint64(end - start)
			}
			if boxSize < uint64(headerSize) || boxSize > uint64(end-start) {
				return format.ErrMalformed
			}
			kind := string(header[4:8])
			payload, next := start+headerSize, start+int64(boxSize)
			switch kind {
			case "ftyp":
				ftyp = ftyp || parent == "" && next-payload >= 8
			case "mdat":
				data = data || parent == "" && next > payload
			case "moov", "trak", "mdia", "udta":
				if err := inspect(payload, next, kind, depth+1); err != nil {
					return err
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
					duration = movieDuration(header)
				}
			case "chpl":
				if parent == "udta" && next-payload <= 68<<10 {
					raw := make([]byte, next-payload)
					if _, err := file.ReadAt(raw, payload); err != nil {
						return err
					}
					chapters = neroChapters(raw)
				}
			}
			start = next
		}
		return nil
	}
	if err := inspect(0, size, "", 0); err != nil {
		return 0, nil, err
	}
	if !ftyp || !audio || !data {
		return 0, nil, fmt.Errorf("%w: не найдена аудиодорожка M4B", format.ErrMalformed)
	}
	if duration > 0 && len(chapters) != 0 && chapters[len(chapters)-1].StartMS >= duration {
		chapters = nil
	}
	return duration, chapters, nil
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
