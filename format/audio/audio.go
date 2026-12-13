// Package audio описывает локальное аудио без декодирования и перекодирования.
package audio

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"math"
)

type Handler struct {
	id, mime string
	options  format.Options
}

func NewMP3(o format.Options) *Handler {
	return &Handler{id: "mp3", mime: "audio/mpeg", options: o.WithDefaults()}
}

func NewM4B(o format.Options) *Handler {
	return &Handler{id: "m4b", mime: "audio/mp4", options: o.WithDefaults()}
}

func (h *Handler) ID() string           { return h.id }
func (h *Handler) Extensions() []string { return []string{"." + h.id} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, TOC: true}
}

func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	doc, err := h.open(ctx, name, false)
	if err != nil {
		return book.Metadata{}, err
	}
	return doc.Metadata, nil
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	return h.open(ctx, name, true)
}

func (h *Handler) open(ctx context.Context, name string, identity bool) (*book.Document, error) {
	f, err := content.OpenFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	track := book.AudioTrack{MIME: h.mime, Size: info.Size()}
	var details audioDetails
	if h.id == "m4b" {
		details, err = inspectMP4(ctx, f, track.Size, h.options.MaxResourceBytes)
	} else {
		details, err = inspectMP3(ctx, f, track.Size, h.options.MaxResourceBytes)
	}
	if err != nil {
		return nil, err
	}
	title := content.FileTitle(name)
	if details.title != "" {
		title = details.title
	}
	if len(details.chapters) == 0 {
		details.chapters = []book.AudioChapter{{}}
	}
	track.DurationMS = details.durationMS
	doc := &book.Document{
		Metadata: book.Metadata{Title: title, Narrator: details.narrator, DurationMS: details.durationMS},
		Format:   h.id, Capabilities: h.Capabilities(),
		Audio: &book.AudioBook{Tracks: []book.AudioTrack{track}, Chapters: details.chapters},
	}
	setAudioCover(doc, h.options, details.cover)
	if !identity {
		return doc, ctx.Err()
	}
	doc.ContentID, err = audioContentID(ctx, f, track.Size)
	return doc, err
}

type audioDetails struct {
	title, narrator string
	durationMS      int64
	chapters        []book.AudioChapter
	cover           []byte
}

func setAudioCover(document *book.Document, options format.Options, raw []byte) {
	if len(raw) == 0 {
		return
	}
	resources := content.NewResourceSet(options)
	if id, err := resources.AddImage(raw); err == nil {
		document.Metadata.CoverID, document.Resources = id, resources.Values
	}
}

func audioContentID(ctx context.Context, file io.Reader, bytes int64) (string, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(content.Reader{Context: ctx, Source: file}, bytes+1))
	if err != nil {
		return "", err
	}
	if size != bytes {
		return "", fmt.Errorf("%w: аудиофайл изменился при чтении", format.ErrMalformed)
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), ctx.Err()
}

func mp3Start(r io.ReaderAt, size int64) int64 {
	var tag [10]byte
	if _, err := r.ReadAt(tag[:], 0); err != nil {
		return -1
	}
	var offset int64
	if string(tag[:3]) == "ID3" {
		if tag[3] < 2 || tag[3] > 4 {
			return -1
		}
		offset = syncsafe(tag[6:])
		if offset < 0 {
			return -1
		}
		offset += 10
		if tag[3] == 4 && tag[5]&16 != 0 {
			offset += 10
		}
	}
	probe := make([]byte, max(0, min(size-offset, 4096)))
	n, _ := r.ReadAt(probe, offset)
	probe = probe[:n]
	for i := 0; i+4 <= n; i++ {
		frame, _, _ := mp3Frame(binary.BigEndian.Uint32(probe[i:]))
		// Проверяем ещё один кадр, чтобы не принять совпадение в теге за аудио.
		if frame > 0 && i+frame+4 <= n {
			if next, _, _ := mp3Frame(binary.BigEndian.Uint32(probe[i+frame:])); next > 0 {
				return offset + int64(i)
			}
		}
	}
	return -1
}

func mp3Frame(header uint32) (length, samples, sampleRate int) {
	version, layer := header>>19&3, header>>17&3
	bitrate, sample := header>>12&15, header>>10&3
	if header&0xffe00000 != 0xffe00000 || version == 1 || layer != 1 || bitrate == 0 || bitrate == 15 || sample == 3 {
		return 0, 0, 0
	}
	rates := [...]int{44100, 48000, 32000}
	high := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	low := [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
	frequency, bits := rates[sample], high[bitrate]
	samples = 1152
	if version != 3 {
		frequency /= 2
		if version == 0 {
			frequency /= 2
		}
		bits, samples = low[bitrate], 576
	}
	return samples*125*bits/frequency + int(header>>9&1), samples, frequency
}

func inspectMP3(ctx context.Context, file io.ReaderAt, size, coverLimit int64) (audioDetails, error) {
	start := mp3Start(file, size)
	if start < 0 {
		return audioDetails{}, fmt.Errorf("%w: не найдены кадры MP3", format.ErrMalformed)
	}
	tags := readTrackTags(file, size, coverLimit)
	details := audioDetails{title: tags.title, narrator: tags.narrator, chapters: tags.chapters, cover: tags.cover}
	details.durationMS = mp3Duration(ctx, file, start, size)
	if details.durationMS > 0 && len(details.chapters) > 0 && details.chapters[len(details.chapters)-1].StartMS >= details.durationMS {
		details.chapters = nil
	}
	return details, ctx.Err()
}

func mp3Duration(ctx context.Context, file io.ReaderAt, start, size int64) int64 {
	// Считаем семплы из кадров без декодирования звука и без предположения о битрейте.
	end := mp3AudioEnd(file, start, size)
	input := content.Reader{Context: ctx, Source: io.NewSectionReader(file, start, end-start)}
	reader := bufio.NewReaderSize(input, 32<<10)
	var totalSamples int64
	var rate int
	for start < end {
		head, err := reader.Peek(4)
		if err != nil {
			return 0
		}
		length, samples, frequency := mp3Frame(binary.BigEndian.Uint32(head))
		if length == 0 {
			return 0
		}
		if rate != 0 && frequency != rate {
			return 0
		}
		rate = frequency
		totalSamples += int64(samples)
		if _, err := reader.Discard(length); err != nil {
			return 0
		}
		start += int64(length)
	}
	if rate == 0 || totalSamples*1000/int64(rate) > math.MaxInt32 {
		return 0
	}
	return totalSamples * 1000 / int64(rate)
}

func mp3AudioEnd(file io.ReaderAt, start, end int64) int64 {
	var footer [32]byte
	if end-start >= 128 {
		if _, err := file.ReadAt(footer[:3], end-128); err == nil && string(footer[:3]) == "TAG" {
			end -= 128
		}
	}
	if end-start < 32 {
		return end
	}
	if _, err := file.ReadAt(footer[:], end-32); err != nil || string(footer[:8]) != "APETAGEX" {
		return end
	}
	version := binary.LittleEndian.Uint32(footer[8:12])
	length := int64(binary.LittleEndian.Uint32(footer[12:16]))
	flags := binary.LittleEndian.Uint32(footer[20:24])
	if (version != 1000 && version != 2000) || length < 32 || length > end-start || flags&0x60000000 != 0 {
		return end
	}
	if flags&0x80000000 != 0 {
		length += 32
		var header [32]byte
		if length > end-start {
			return end
		}
		if _, err := file.ReadAt(header[:], end-length); err != nil ||
			string(header[:20]) != string(footer[:20]) || binary.LittleEndian.Uint32(header[20:24])&0x20000000 == 0 {
			return end
		}
	}
	return end - length
}
