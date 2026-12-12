package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"libreshelf/book"
)

func TestAndroidOpusCompatibilityStagesCachedSpeech(t *testing.T) {
	// Отрывок речи Shtorm длительностью 64 мс в производственном формате FFmpeg/libopus.
	const encoded = "T2dnUwACAAAAAAAAAAAhfblpAAAAAD5AcrUBE09wdXNIZWFkAQE4AcBdAAAAAABPZ2dTAAAAAAAAAAAAACF9uWkBAAAAcsRD" +
		"qwE8T3B1c1RhZ3MMAAAATGF2ZjYzLjEuMTAyAQAAABwAAABlbmNvZGVyPUxhdmM2My4xLjEwMiBsaWJvcHVzT2dnUwAEOA0A" +
		"AAAAAAAhfblpAgAAACtuw9wEd36DeWiBp6SNWb8MpM6xnBf3mNexceONILOxJdA7BOitgESy+yvVrGKinTEGEjG1zSWub3jt" +
		"DxmK6CrIwwD6Z3JUPn/5GRJRP/TPBEbPUppSz1fMidlqJvCDV+DLlJL3NRt/AmFXKrJEgwEjrR2GqtsPbciO1uGUrcPSaIKq" +
		"x4I2x0Q4CCxi96jaWoGSjrsduEBDJpXcKZobsenmsePJhy1SE0+I5OnoQoEAo3E2QnUcoUANEJ8eIQFLC67uyUYgGixHEHv2" +
		"phdyoSqVYfYj6cDVGCarV3JYIRqU54MuVKuVbtPUxgN9CwDcsAGLBSxludLN8n3yXZWTaKXfpV8FRtSpZqadHyO0NOOLqE7Q" +
		"J3bpNDdq2KKxlF5DWJoURd2BQ9Eq8d9ha/Fmg/MVhMVsHcOcw/WBh0CDc2QNiPzWoguoeKBW0DfHDol/vAkaponM8CqQiLyM" +
		"kGXWkQdT18ZUlVprzDxK6nbb57iAs4y7NG5ognxP+M9f0jZkbOdoox/c7KCXB+B0opjlf6+JJgZmDzbPFBD4MejFk/oLIIsb" +
		"TTpRCLPjcsfKtQ8CLFHa+w5sSzP3tEroN5rUN3Makq0XZMPKD7SLbT2y15jxDKeOpVaJ6yYNOaNGTSWQ7VZggfhjSw89U0VW" +
		"obONI21jwLicACKRAV27"
	ogg, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	library := &localLibrary{dir: t.TempDir()}
	s := &readerSession{local: library, compatibilityAudio: true}
	voice := nativeNarrationVoice{ID: "test-voice"}
	phrase := nativePhrase{position: book.Position{ContentID: "test-content"}, end: 16}
	damaged := nativePhrase{position: book.Position{ContentID: "test-content", Block: 1}, end: 16}
	if err := library.saveNativeAudio(t.Context(), voice, phrase, ogg); err != nil {
		t.Fatal(err)
	}
	if err := library.saveNativeAudio(t.Context(), voice, damaged, ogg[:len(ogg)-1]); err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	path, err := s.nativeAudio(t.Context(), "", voice, phrase, stage)
	if err != nil || filepath.Ext(path) != ".wav" {
		t.Fatalf("фрагмент для совместимого плеера: %q, %v", path, err)
	}
	wave, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(wave) != 44+3072*2 || string(wave[:4]) != "RIFF" || string(wave[8:12]) != "WAVE" ||
		binary.LittleEndian.Uint32(wave[24:]) != 48000 || binary.LittleEndian.Uint32(wave[40:]) != 3072*2 {
		t.Fatalf("неверный формат или длительность PCM: %d байт", len(wave))
	}
	var peak int16
	for offset := 44; offset < len(wave); offset += 2 {
		peak = max(peak, int16(binary.LittleEndian.Uint16(wave[offset:])))
	}
	if peak <= 500 {
		t.Fatalf("фрагмент не содержит слышимой речи: пиковая амплитуда %d", peak)
	}
	if _, err := s.nativeAudio(t.Context(), "", voice, damaged, stage); !errors.Is(err, errOfflineNarrationMissing) {
		t.Fatalf("повреждённая копия должна считаться отсутствующей: %v", err)
	}
	if _, err := os.Stat(library.nativeAudioPath(voice.ID, damaged)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("повреждённый файл остался в кеше: %v", err)
	}
	if got, err := os.ReadFile(library.nativeAudioPath(voice.ID, phrase)); err != nil || !bytes.Equal(got, ogg) {
		t.Fatalf("исходный Opus не сохранился: %v", err)
	}
}
