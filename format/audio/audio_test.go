package audio

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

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
