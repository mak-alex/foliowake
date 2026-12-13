package audio

import (
	"context"
	"encoding/binary"
	"io"
	"libreshelf/book"
	"math"
	"sort"

	"golang.org/x/text/encoding/unicode"
)

const maxQuickTimeChapters = 4096

func quickTimeChapters(ctx context.Context, file io.ReaderAt, tracks, media []mp4Box, durationMS int64) []book.AudioChapter {
	budget := 4096
	trackBoxes := make(map[uint32]map[string]mp4Box)
	var target uint32
	for _, track := range tracks {
		boxes := chapterBoxes(ctx, file, track, &budget)
		header := chapterBoxData(file, boxes["tkhd"], 128)
		id := mp4TrackField(header)
		if id == 0 {
			continue
		}
		if trackBoxes[id] != nil {
			return nil
		}
		trackBoxes[id] = boxes
		if target == 0 && header[3]&1 != 0 {
			ref := chapterBoxes(ctx, file, boxes["tref"], &budget)["chap"]
			data := chapterBoxData(file, ref, 128)
			for len(data) >= 4 && len(data)%4 == 0 && target == 0 {
				target = binary.BigEndian.Uint32(data[:4])
				data = data[4:]
			}
		}
	}
	track := trackBoxes[target]
	if track == nil {
		return nil
	}
	if edit, exists := track["edts"]; exists {
		list := chapterBoxData(file, chapterBoxes(ctx, file, edit, &budget)["elst"], 32)
		// shortcut: только монтаж без смещения, сложные списки требуют пересчёта шкалы времени.
		if !unshiftedChapterEdits(list) {
			return nil
		}
	}
	metadata := chapterBoxes(ctx, file, track["mdia"], &budget)
	scale := uint64(mp4TrackField(chapterBoxData(file, metadata["mdhd"], 64)))
	info := chapterBoxes(ctx, file, metadata["minf"], &budget)
	table := chapterBoxes(ctx, file, info["stbl"], &budget)
	description := chapterBoxData(file, table["stsd"], 4096)
	if scale == 0 || len(description) < 24 || binary.BigEndian.Uint32(description[:4]) != 0 ||
		binary.BigEndian.Uint32(description[4:8]) != 1 || binary.BigEndian.Uint32(description[8:12]) != uint32(len(description)-8) ||
		(string(description[12:16]) != "text" && string(description[12:16]) != "tx3g") ||
		binary.BigEndian.Uint16(description[22:24]) != 1 || table["ctts"].kind != "" {
		return nil
	}
	dref := chapterBoxes(ctx, file, info["dinf"], &budget)["dref"]
	localRef := chapterBoxData(file, dref, 20)
	if len(localRef) != 20 || binary.BigEndian.Uint32(localRef[4:8]) != 1 ||
		binary.BigEndian.Uint32(localRef[8:12]) != 12 ||
		(string(localRef[12:16]) != "url " && string(localRef[12:16]) != "alis") || binary.BigEndian.Uint32(localRef[16:20]) != 1 {
		return nil
	}
	return chapterSamples(ctx, file, table, media, scale, durationMS)
}

func chapterBoxes(ctx context.Context, file io.ReaderAt, parent mp4Box, budget *int) map[string]mp4Box {
	boxes := make(map[string]mp4Box)
	for at := parent.start; at < parent.end; {
		if *budget <= 0 || ctx.Err() != nil {
			return nil
		}
		*budget -= 1
		box, err := readMP4Box(file, at, parent.end)
		if err != nil {
			return nil
		}
		boxes[box.kind] = box
		at = box.end
	}
	return boxes
}

func chapterBoxData(file io.ReaderAt, box mp4Box, limit int64) []byte {
	size := box.end - box.start
	if size <= 0 || size > limit {
		return nil
	}
	data := make([]byte, size)
	if _, err := file.ReadAt(data, box.start); err != nil {
		return nil
	}
	return data
}

// У tkhd и mdhd поле после двух дат содержит соответственно ID или временную шкалу.
func mp4TrackField(header []byte) uint32 {
	if len(header) >= 16 && header[0] == 0 {
		return binary.BigEndian.Uint32(header[12:16])
	}
	if len(header) >= 24 && header[0] == 1 {
		return binary.BigEndian.Uint32(header[20:24])
	}
	return 0
}

func unshiftedChapterEdits(data []byte) bool {
	return len(data) == 20 && binary.BigEndian.Uint32(data[:4]) == 0 &&
		binary.BigEndian.Uint32(data[4:8]) == 1 && binary.BigEndian.Uint32(data[12:16]) == 0 &&
		binary.BigEndian.Uint32(data[16:20]) == 1<<16 ||
		len(data) == 28 && binary.BigEndian.Uint32(data[:4]) == 1<<24 &&
			binary.BigEndian.Uint32(data[4:8]) == 1 && binary.BigEndian.Uint64(data[16:24]) == 0 &&
			binary.BigEndian.Uint32(data[24:28]) == 1<<16
}

func chapterTable(file io.ReaderAt, box mp4Box, width int) []byte {
	data := chapterBoxData(file, box, int64(8+maxQuickTimeChapters*width))
	if len(data) < 8 || binary.BigEndian.Uint32(data[:4]) != 0 ||
		uint64(binary.BigEndian.Uint32(data[4:8]))*uint64(width) != uint64(len(data)-8) {
		return nil
	}
	return data[8:]
}

func chapterSamples(ctx context.Context, file io.ReaderAt, table map[string]mp4Box, media []mp4Box, scale uint64, durationMS int64) []book.AudioChapter {
	sizes := chapterBoxData(file, table["stsz"], 12+4*maxQuickTimeChapters)
	if len(sizes) < 12 || binary.BigEndian.Uint32(sizes[:4]) != 0 {
		return nil
	}
	fixed, count := binary.BigEndian.Uint32(sizes[4:8]), int(binary.BigEndian.Uint32(sizes[8:12]))
	sizes = sizes[12:]
	if count <= 0 || count > maxQuickTimeChapters ||
		fixed == 0 && len(sizes) != 4*count || fixed != 0 && len(sizes) != 0 {
		return nil
	}

	offsetWidth := 4
	offsets := chapterTable(file, table["stco"], offsetWidth)
	if table["co64"].kind != "" {
		offsetWidth = 8
		offsets = chapterTable(file, table["co64"], offsetWidth)
	}
	chunks := len(offsets) / offsetWidth
	mapping := chapterTable(file, table["stsc"], 12)
	timing := chapterTable(file, table["stts"], 8)
	times := make([]int64, 0, count)
	var ticks uint64
	for len(timing) > 0 {
		run, delta := int(binary.BigEndian.Uint32(timing[:4])), uint64(binary.BigEndian.Uint32(timing[4:8]))
		if run <= 0 || run > count-len(times) || delta == 0 {
			return nil
		}
		for range run {
			ms := int64(ticks * 1000 / scale)
			if ms > math.MaxInt32 || (durationMS > 0 && ms >= durationMS) || len(times) > 0 && ms <= times[len(times)-1] {
				return nil
			}
			times = append(times, ms)
			ticks += delta
		}
		timing = timing[8:]
	}
	if len(times) != count {
		return nil
	}

	out := make([]book.AudioChapter, 0, count)
	chunk, titleBudget := 0, 1<<20
	for len(mapping) > 0 {
		first := int(binary.BigEndian.Uint32(mapping[:4]))
		perChunk := int(binary.BigEndian.Uint32(mapping[4:8]))
		if first != chunk+1 || perChunk <= 0 || binary.BigEndian.Uint32(mapping[8:12]) != 1 {
			return nil
		}
		mapping = mapping[12:]
		last := chunks
		if len(mapping) > 0 {
			last = int(binary.BigEndian.Uint32(mapping[:4])) - 1
		}
		if last <= chunk || last > chunks || perChunk > (count-len(out))/(last-chunk) {
			return nil
		}
		for ; chunk < last; chunk++ {
			var offset uint64
			if offsetWidth == 4 {
				offset = uint64(binary.BigEndian.Uint32(offsets[:4]))
			} else {
				offset = binary.BigEndian.Uint64(offsets[:8])
			}
			offsets = offsets[offsetWidth:]
			for range perChunk {
				if ctx.Err() != nil || offset > math.MaxInt64 {
					return nil
				}
				size := fixed
				if fixed == 0 {
					size = binary.BigEndian.Uint32(sizes[:4])
					sizes = sizes[4:]
				}
				title, ok := chapterSampleText(file, media, int64(offset), int64(size), &titleBudget)
				if !ok {
					return nil
				}
				out = append(out, book.AudioChapter{Title: title, StartMS: times[len(out)]})
				offset += uint64(size)
			}
		}
	}
	if len(out) != count || chunk != chunks {
		return nil
	}
	return out
}

func chapterSampleText(file io.ReaderAt, media []mp4Box, offset, size int64, budget *int) (string, bool) {
	i := sort.Search(len(media), func(i int) bool { return media[i].end > offset })
	if i == len(media) || offset < media[i].start || size < 2 || size > media[i].end-offset {
		return "", false
	}
	var prefix [2]byte
	if _, err := file.ReadAt(prefix[:], offset); err != nil {
		return "", false
	}
	n := int(binary.BigEndian.Uint16(prefix[:]))
	if int64(n) > size-2 || n > 4096 || n > *budget {
		return "", false
	}
	*budget -= n
	data := make([]byte, n)
	if _, err := file.ReadAt(data, offset+2); err != nil {
		return "", false
	}
	if n >= 2 && (data[0] == 0xfe && data[1] == 0xff || data[0] == 0xff && data[1] == 0xfe) {
		var err error
		data, err = unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder().Bytes(data)
		if err != nil {
			return "", false
		}
	}
	return mp4Text(data), true
}
