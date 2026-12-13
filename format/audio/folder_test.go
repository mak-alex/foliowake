package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"libreshelf/book"
	"libreshelf/format"
)

func TestFolderOrdersAndRejectsAmbiguousAlbums(t *testing.T) {
	raw, err := os.ReadFile("../../tests/testdata/audiobook-sine.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw[:3]) == "ID3" {
		raw = raw[10+syncsafe(raw[6:10]):]
	}
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	put := func(path string, bytes []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), bytes, 0600); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"00 Пролог.mp3", "001_Глава IV.MP3", "02. Часть.mp3", "10 — Эпилог.mp3",
		"Disc 2/03 Глава IV.mp3", "Disc 2/Глава V.mp3", "Disc 2/Глава IX.mp3"}
	for i := len(want) - 1; i >= 0; i-- {
		put(want[i], raw)
	}
	put("Другое издание/01.mp3", raw)
	ctx := t.Context()
	const limit = 8 << 20
	getPaths := func(plan FolderPlan) []string {
		var result []string
		for _, track := range plan.Tracks {
			result = append(result, track.Path)
		}
		return result
	}
	plan, err := PlanFolder(ctx, root, "Порядок дорожек", "", limit)
	if err != nil || plan.Order != "filename" || !reflect.DeepEqual(getPaths(plan), want) {
		t.Fatalf("естественный порядок: %v, %v", getPaths(plan), err)
	}
	// Порядок тегов отличается от имён. Дорожка 00 остаётся первой.
	for i, filename := range want {
		number := []string{"00/20", "10/20", "2/20", "3/20", "4/20", "5/20", "6/20"}[i]
		put(filename, taggedMP3(raw, "Один альбом", number))
	}
	sorted, err := PlanFolder(ctx, root, "", "", limit)
	if err != nil || sorted.Order != "tags" || sorted.Title != "Один альбом" || sorted.Tracks[0].Number != 0 ||
		sorted.Tracks[1].Path != want[2] || len(sorted.Tracks) != len(want) {
		t.Fatalf("порядок по ID3: %v, %v", getPaths(sorted), err)
	}
	put(want[2], taggedMP3(raw, "Другой альбом", "2/20"))
	if _, err := PlanFolder(ctx, root, "", "", limit); err == nil {
		t.Fatal("папка с разными альбомами получила общий порядок")
	}
	put("Выбранные дорожки.m3u8", []byte("\ufeff#EXTM3U\n"+want[2]+"\n"+want[0]+"\n"))
	playlist, err := PlanFolder(ctx, root, "Выбор", "Выбранные дорожки.m3u8", limit)
	if err != nil || playlist.Order != "playlist" || !reflect.DeepEqual(getPaths(playlist), []string{want[2], want[0]}) {
		t.Fatalf("явный плейлист: %v, %v", getPaths(playlist), err)
	}
	var archive bytes.Buffer
	if err := WriteFolder(ctx, root, playlist, &archive, limit); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "Выбор.audiobook")
	if err := os.WriteFile(file, archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := NewAlbum(format.Options{}).Open(ctx, file)
	if err != nil || doc.Metadata.Title != "Выбор" || len(doc.Audio.Tracks) != 2 || doc.Audio.Chapters[1].Track != 1 {
		t.Fatalf("открытие сборника: %#v, %v", doc, err)
	}
	track := doc.Audio.Tracks[1]
	if got := archive.Bytes()[track.Offset : track.Offset+track.Size]; !bytes.Equal(got, taggedMP3(raw, "Один альбом", "00/20")) {
		t.Fatal("байтовая дорожка сборника изменилась")
	}
	put(want[0], taggedMP3(raw, "Изменённый файл", "00/20"))
	if err := WriteFolder(ctx, root, playlist, io.Discard, limit); err == nil {
		t.Fatal("сборник принят после изменения проверенной дорожки")
	}
	for _, ref := range []string{"../old.mp3", "/tmp/old.mp3", "https://example.test/book.mp3"} {
		put("invalid.m3u", []byte(ref))
		if _, err := PlanFolder(ctx, root, "", "invalid.m3u", limit); err == nil {
			t.Fatalf("небезопасная ссылка принята: %q", ref)
		}
	}
}

func TestAlbumLimitsEmbeddedChaptersAndKeepsConfirmedCUE(t *testing.T) {
	dir := t.TempDir()
	raw, err := os.ReadFile("../../tests/testdata/audiobook-id3.mp3")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"01.mp3": raw,
		"02.mp3": raw,
		"chapters.cue": []byte("FILE \"01.mp3\" MP3\nTRACK 01 AUDIO\nTITLE \"First cue\"\nINDEX 01 00:00:00\n" +
			"FILE \"02.mp3\" MP3\nTRACK 02 AUDIO\nTITLE \"Second cue\"\nINDEX 01 00:00:00\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx := t.Context()
	const limit = 1 << 20
	build := func(playlist, path string) string {
		t.Helper()
		plan, err := PlanFolder(ctx, root, "Аудиокнига", playlist, limit)
		if err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		if err := WriteFolder(ctx, root, plan, &data, limit); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, path)
		if err := os.WriteFile(file, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	album := build("", "embedded.audiobook")
	if _, err := NewAlbum(format.Options{MaxChapters: 3}).Open(ctx, album); !errors.Is(err, format.ErrLimit) {
		t.Fatalf("встроенные главы превысили лимит: %v", err)
	}
	standalone, err := NewMP3(format.Options{}).Open(ctx, filepath.Join(dir, "01.mp3"))
	if err != nil || len(standalone.Audio.Chapters) != 2 {
		t.Fatalf("ожидались две встроенные главы: %+v, %v", standalone, err)
	}
	want := append(slices.Clone(standalone.Audio.Chapters), standalone.Audio.Chapters...)
	for i := 2; i < len(want); i++ {
		want[i].Track = 1
	}
	embedded, err := NewAlbum(format.Options{MaxChapters: len(want)}).Open(ctx, album)
	if err != nil || !slices.Equal(embedded.Audio.Chapters, want) {
		t.Fatalf("при допустимом лимите изменилось встроенное оглавление: %+v, %v", embedded, err)
	}
	confirmed, err := NewAlbum(format.Options{MaxChapters: 2}).Open(ctx, build("chapters.cue", "confirmed.audiobook"))
	if err != nil || !slices.Equal(confirmed.Audio.Chapters, []book.AudioChapter{{Title: "First cue"}, {Title: "Second cue", Track: 1}}) ||
		confirmed.Metadata.DurationMS != embedded.Metadata.DurationMS || confirmed.Metadata.CoverID != standalone.Metadata.CoverID {
		t.Fatalf("оглавление CUE, обложка или длительность потерялись: %+v, %v", confirmed, err)
	}
}

func taggedMP3(raw []byte, album, track string) []byte {
	var frames bytes.Buffer
	for _, entry := range [][2]string{{"TALB", album}, {"TRCK", track}} {
		var header [10]byte
		copy(header[:4], entry[0])
		binary.BigEndian.PutUint32(header[4:8], uint32(len(entry[1])+1))
		frames.Write(header[:])
		frames.WriteByte(3)
		frames.WriteString(entry[1])
	}
	tag := []byte("ID3\x04\x00\x00\x00\x00\x00\x00")
	size := frames.Len()
	for i := len(tag) - 1; i >= 6; i-- {
		tag[i] = byte(size & 127)
		size >>= 7
	}
	return append(append(tag, frames.Bytes()...), raw...)
}

func TestFolderPlaylistRejectsSymlink(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside.mp3")
	if err := os.WriteFile(target, []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(directory, "linked.mp3")); err != nil {
		t.Skip(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "linked.m3u"), []byte("linked.mp3"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if _, err := PlanFolder(t.Context(), root, "", "linked.m3u", 1<<20); err == nil || !strings.Contains(err.Error(), "обычный файл") {
		t.Fatalf("символьная ссылка принята: %v", err)
	}
}

func TestFolderCUERejectsExternalFilesAndInvalidTimes(t *testing.T) {
	directory := t.TempDir()
	raw, err := os.ReadFile("../../tests/testdata/audiobook-sine.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "tone.mp3"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	for _, cue := range []string{
		"FILE ../tone.mp3 MP3\nTRACK 01 AUDIO\nINDEX 01 00:00:00\n",
		"FILE tone.mp3 MP3\nTRACK 01 AUDIO\nINDEX 01 00:00:75\n",
		"FILE tone.mp3 MP3\nTRACK 01 AUDIO\nINDEX 01 00:12:00\n",
		"FILE tone.mp3 MP3\nTRACK 01 AUDIO\nINDEX 01 00:01:00\nTRACK 02 AUDIO\nINDEX 01 00:00:00\n",
	} {
		if err := os.WriteFile(filepath.Join(directory, "tone.cue"), []byte(cue), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := PlanFolder(t.Context(), root, "", "tone.cue", 1<<20); err == nil {
			t.Fatalf("некорректный CUE принят: %q", cue)
		}
	}
}
