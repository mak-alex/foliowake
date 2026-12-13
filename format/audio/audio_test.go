package audio

import (
	"bytes"
	"encoding/binary"
	"libreshelf/book"
	"libreshelf/format"
	"os"
	"slices"
	"testing"
)

func TestM4BQuickTimeChapters(t *testing.T) {
	const path = "../../tests/testdata/audiobook-quicktime.m4b"
	doc, err := NewM4B(format.Options{}).Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	want := []book.AudioChapter{{Title: "First cue"}, {Title: "Second cue", StartMS: 1600}}
	if !slices.Equal(doc.Audio.Chapters, want) {
		t.Fatalf("главы QuickTime: %+v, нужны %+v", doc.Audio.Chapters, want)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, atom := range []string{"chap", "stco"} {
		t.Run(atom, func(t *testing.T) {
			altered := bytes.Clone(raw)
			at := bytes.LastIndex(altered, []byte(atom))
			if at < 0 || at+16 > len(altered) {
				t.Fatalf("в тестовом файле нет %q", atom)
			}
			if atom == "chap" {
				copy(altered[at:at+4], "free")
			} else {
				binary.BigEndian.PutUint32(altered[at+12:at+16], ^uint32(0))
			}
			details, err := inspectMP4(t.Context(), bytes.NewReader(altered), int64(len(altered)), 0)
			if err != nil || len(details.chapters) != 0 || details.durationMS != 4000 {
				t.Fatalf("повреждённая дорожка глав изменила аудио: %+v, %v", details, err)
			}
		})
	}
}

func TestMP3DurationSkipsAPEv2AndID3v1(t *testing.T) {
	raw, err := os.ReadFile("../../tests/testdata/audiobook-sine.mp3")
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(data []byte) int64 {
		t.Helper()
		details, err := inspectMP3(t.Context(), bytes.NewReader(data), int64(len(data)), 0)
		if err != nil {
			t.Fatal(err)
		}
		return details.durationMS
	}
	want := inspect(raw)
	if want <= 0 {
		t.Fatal("синтетическая дорожка должна иметь длительность")
	}
	var header, footer [32]byte
	copy(footer[:8], "APETAGEX")
	binary.LittleEndian.PutUint32(footer[8:12], 2000)
	binary.LittleEndian.PutUint32(footer[12:16], 32)
	binary.LittleEndian.PutUint32(footer[20:24], 0x80000000)
	header = footer
	binary.LittleEndian.PutUint32(header[20:24], 0xa0000000)
	id3 := make([]byte, 128)
	copy(id3, "TAG")
	data := bytes.Join([][]byte{raw, header[:], footer[:], id3}, nil)
	if got := inspect(data); got != want {
		t.Fatalf("метаданные изменили длительность: %d вместо %d", got, want)
	}
}
