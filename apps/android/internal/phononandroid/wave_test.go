package phononandroid

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWavePreservesExistingAudioWhenCancelled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.wav")
	w := make(wave, waveHeaderSize)
	if err := w.appendSamples([]float32{-2, 0, 2}); err != nil {
		t.Fatal(err)
	}
	if err := w.save(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	newWave := make(wave, waveHeaderSize)
	if err := newWave.appendSamples([]float32{0.5}); err != nil {
		t.Fatal(err)
	}
	if err := newWave.save(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("save after cancellation: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 50 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" ||
		binary.LittleEndian.Uint32(data[24:]) != sampleRate ||
		binary.LittleEndian.Uint32(data[40:]) != 6 ||
		int16(binary.LittleEndian.Uint16(data[44:])) != -32767 ||
		int16(binary.LittleEndian.Uint16(data[48:])) != 32767 {
		t.Fatalf("invalid PCM WAV: %x", data)
	}
}
