// Package audio описывает локальное аудио без декодирования и перекодирования.
package audio

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
)

type Handler struct {
	id, mime string
	maxBytes int64
}

func NewMP3(o format.Options) *Handler {
	return &Handler{id: "mp3", mime: "audio/mpeg", maxBytes: o.WithDefaults().MaxFileBytes}
}

func NewM4B(o format.Options) *Handler {
	return &Handler{id: "m4b", mime: "audio/mp4", maxBytes: o.WithDefaults().MaxFileBytes}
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
	f, err := content.OpenFile(ctx, name, h.maxBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	track := book.AudioTrack{MIME: h.mime, Size: info.Size()}
	var chapters []book.AudioChapter
	if h.id == "m4b" {
		track.DurationMS, chapters, err = inspectMP4(ctx, f, track.Size)
	} else if !validMP3(f, track.Size) {
		err = fmt.Errorf("%w: не найдены кадры MP3", format.ErrMalformed)
	}
	if err != nil {
		return nil, err
	}
	title := content.FileTitle(name)
	if len(chapters) == 0 {
		chapters = []book.AudioChapter{{}}
	}
	doc := &book.Document{
		Metadata: book.Metadata{Title: title}, Format: h.id, Capabilities: h.Capabilities(),
		Audio: &book.AudioBook{Tracks: []book.AudioTrack{track}, Chapters: chapters},
	}
	if !identity {
		return doc, ctx.Err()
	}
	doc.ContentID, err = audioContentID(ctx, f, track.Size)
	return doc, err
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

func validMP3(r io.ReaderAt, size int64) bool {
	var tag [10]byte
	if _, err := r.ReadAt(tag[:], 0); err != nil {
		return false
	}
	var offset int64
	if string(tag[:3]) == "ID3" {
		if tag[3] < 2 || tag[3] > 4 {
			return false
		}
		offset = syncsafe(tag[6:])
		if offset < 0 {
			return false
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
		frame := mp3FrameLength(binary.BigEndian.Uint32(probe[i:]))
		// Проверяем ещё один кадр, чтобы не принять совпадение в теге за аудио.
		if frame > 0 && i+frame+4 <= n && mp3FrameLength(binary.BigEndian.Uint32(probe[i+frame:])) > 0 {
			return true
		}
	}
	return false
}

func mp3FrameLength(header uint32) int {
	version, layer := header>>19&3, header>>17&3
	bitrate, sample := header>>12&15, header>>10&3
	if header&0xffe00000 != 0xffe00000 || version == 1 || layer != 1 || bitrate == 0 || bitrate == 15 || sample == 3 {
		return 0
	}
	rates := [...]int{44100, 48000, 32000}
	high := [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}
	low := [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}
	frequency, bits, samples := rates[sample], high[bitrate], 144000
	if version != 3 {
		frequency /= 2
		if version == 0 {
			frequency /= 2
		}
		bits, samples = low[bitrate], 72000
	}
	return samples*bits/frequency + int(header>>9&1)
}
