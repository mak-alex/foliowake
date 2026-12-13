package audio

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"math"
	"os"
	"strconv"
	"strings"
)

const albumManifestName = "audiobook.json"

type albumManifest struct {
	Version  int                 `json:"version"`
	Title    string              `json:"title"`
	Chapters []string            `json:"chapters"`
	Segments []book.AudioChapter `json:"segments,omitempty"`
}

// Album обрабатывает неизменяемый сборник аудиодорожек из подтверждённой папки.
type Album struct{ options format.Options }

func NewAlbum(o format.Options) *Album { return &Album{options: o.WithDefaults()} }
func (*Album) ID() string              { return "audiobook" }
func (*Album) Extensions() []string    { return []string{".audiobook"} }
func (*Album) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, TOC: true}
}

func (a *Album) Inspect(ctx context.Context, filename string) (book.Metadata, error) {
	doc, err := a.open(ctx, filename, false)
	if err != nil {
		return book.Metadata{}, err
	}
	return doc.Metadata, nil
}

func (a *Album) Open(ctx context.Context, filename string) (*book.Document, error) {
	return a.open(ctx, filename, true)
}

func (a *Album) open(ctx context.Context, filename string, identity bool) (*book.Document, error) {
	file, err := content.OpenFile(ctx, filename, a.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return nil, fmt.Errorf("%w: сборник аудиокниги", format.ErrMalformed)
	}
	entries, err := content.ZIPEntries(archive.File, min(a.options.MaxArchiveEntries, maxFolderTracks+1))
	if err != nil {
		return nil, err
	}
	raw, err := content.ZIPRead(ctx, entries[albumManifestName], min(a.options.MaxResourceBytes, 128<<10))
	if err != nil {
		return nil, err
	}
	var manifest albumManifest
	if err := json.Unmarshal(raw, &manifest); err != nil || manifest.Version != 1 ||
		strings.TrimSpace(manifest.Title) == "" || len(manifest.Chapters) == 0 || len(manifest.Chapters)+1 != len(entries) {
		return nil, fmt.Errorf("%w: оглавление аудиокниги", format.ErrMalformed)
	}
	audio := &book.AudioBook{}
	doc := &book.Document{Metadata: book.Metadata{Title: manifest.Title}, Format: a.ID(), Capabilities: a.Capabilities(), Audio: audio}
	var duration int64
	missingDuration, uncertainNarrator := false, false
	for index, title := range manifest.Chapters {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry := entries[albumTrackName(index)]
		if entry == nil || !entry.Mode().IsRegular() || entry.Method != zip.Store || entry.Flags&1 != 0 ||
			entry.CompressedSize64 != entry.UncompressedSize64 || entry.UncompressedSize64 > uint64(size) {
			return nil, fmt.Errorf("%w: дорожка %d в сборнике", format.ErrMalformed, index+1)
		}
		offset, err := entry.DataOffset()
		length := int64(entry.UncompressedSize64)
		if err != nil || offset < 0 || offset > size || length <= 0 || length > size-offset {
			return nil, fmt.Errorf("%w: данные дорожки %d", format.ErrMalformed, index+1)
		}
		coverLimit := a.options.MaxResourceBytes
		if doc.Metadata.CoverID != "" {
			coverLimit = 0
		}
		details, err := inspectMP3(ctx, io.NewSectionReader(file, offset, length), length, coverLimit)
		if err != nil {
			return nil, err
		}
		audio.Tracks = append(audio.Tracks, book.AudioTrack{MIME: "audio/mpeg", Offset: offset, Size: length, DurationMS: details.durationMS})
		duration += details.durationMS
		missingDuration = missingDuration || details.durationMS == 0
		setAudioCover(doc, a.options, details.cover)
		if index == 0 {
			doc.Metadata.Narrator = details.narrator
		} else if !strings.EqualFold(doc.Metadata.Narrator, details.narrator) {
			uncertainNarrator = true
		}
		if len(manifest.Segments) != 0 {
			continue
		}
		if len(details.chapters) == 0 {
			details.chapters = []book.AudioChapter{{Title: title}}
		}
		if len(details.chapters) > a.options.MaxChapters-len(audio.Chapters) {
			return nil, fmt.Errorf("%w: число глав аудиокниги", format.ErrLimit)
		}
		for _, chapter := range details.chapters {
			chapter.Track = index
			audio.Chapters = append(audio.Chapters, chapter)
		}
	}
	if !missingDuration {
		doc.Metadata.DurationMS = duration
	}
	if uncertainNarrator {
		doc.Metadata.Narrator = ""
	}
	if len(manifest.Segments) != 0 {
		if len(manifest.Segments) > maxFolderTracks || !validAlbumChapters(manifest.Segments, audio.Tracks) {
			return nil, fmt.Errorf("%w: главы аудиокниги", format.ErrMalformed)
		}
		audio.Chapters = manifest.Segments
	}
	if identity {
		doc.ContentID, err = audioContentID(ctx, file, size)
	}
	return doc, err
}

func validAlbumChapters(chapters []book.AudioChapter, tracks []book.AudioTrack) bool {
	lastTrack, lastTime := -1, int64(0)
	for _, chapter := range chapters {
		track := chapter.Track
		if track < 0 || track >= len(tracks) || track < lastTrack || track > lastTrack+1 ||
			chapter.StartMS < 0 || chapter.StartMS > math.MaxInt32 {
			return false
		}
		if (track == lastTrack && chapter.StartMS <= lastTime) || (track != lastTrack && chapter.StartMS != 0) {
			return false
		}
		if duration := tracks[track].DurationMS; duration > 0 && chapter.StartMS >= duration {
			return false
		}
		lastTrack, lastTime = track, chapter.StartMS
	}
	return lastTrack+1 == len(tracks)
}

func albumTrackName(index int) string { return "tracks/" + strconv.Itoa(index) + ".mp3" }

// FolderArchiveSize возвращает верхнюю границу размера сборника с заголовками ZIP.
func FolderArchiveSize(plan FolderPlan) (int64, error) {
	_, size, err := folderArchiveDetails(plan)
	return size, err
}

func folderArchiveDetails(plan FolderPlan) ([]byte, int64, error) {
	manifest := albumManifest{Version: 1, Title: plan.Title, Segments: plan.Chapters}
	size := int64(len(plan.Tracks)+1) * 256
	for _, track := range plan.Tracks {
		manifest.Chapters = append(manifest.Chapters, track.Title)
		size += track.Size
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, 0, err
	}
	if len(raw) > 128<<10 {
		return nil, 0, fmt.Errorf("%w: размер сборника MP3", format.ErrLimit)
	}
	return raw, size + int64(len(raw)), nil
}

// WriteFolder собирает воспроизводимый пакет и проверяет каждый файл перед публикацией.
func WriteFolder(ctx context.Context, root *os.Root, plan FolderPlan, dst io.Writer, maxBytes int64) error {
	raw, size, err := folderArchiveDetails(plan)
	if err != nil {
		return err
	}
	if size > maxBytes {
		return fmt.Errorf("%w: размер сборника MP3", format.ErrLimit)
	}
	archive := zip.NewWriter(dst)
	entry, err := archive.CreateHeader(&zip.FileHeader{Name: albumManifestName, Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := entry.Write(raw); err != nil {
		return err
	}
	for index, track := range plan.Tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		header := &zip.FileHeader{Name: albumTrackName(index), Method: zip.Store}
		header.SetMode(0600)
		output, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		file, size, err := openFolderFile(root, track.Path)
		if err != nil {
			return err
		}
		if size != track.Size {
			file.Close()
			return fmt.Errorf("дорожка изменилась после предпросмотра: %s", track.Path)
		}
		hash := sha256.New()
		copied, err := io.Copy(io.MultiWriter(output, hash), io.LimitReader(content.Reader{Context: ctx, Source: file}, size+1))
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		if copied != size || !bytes.Equal(hash.Sum(nil), track.digest[:]) {
			return fmt.Errorf("дорожка изменилась после предпросмотра: %s", track.Path)
		}
	}
	return archive.Close()
}
