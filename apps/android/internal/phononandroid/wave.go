package phononandroid

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
)

const (
	waveHeaderSize = 44
	maxWaveSize    = 16 << 20
	sampleRate     = 24000
)

var errInvalidAudio = errors.New("некорректный объём звука Phonon")

type wave []byte

func (w *wave) appendSamples(samples []float32) error {
	if len(samples) > (maxWaveSize-len(*w))/2 {
		return errInvalidAudio
	}
	for _, sample := range samples {
		if math.IsNaN(float64(sample)) {
			sample = 0
		}
		*w = binary.LittleEndian.AppendUint16(*w, uint16(int16(32767*min(1, max(-1, sample)))))
	}
	return nil
}

func (w wave) save(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(w) <= waveHeaderSize {
		return errInvalidAudio
	}
	copy(w, "RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	binary.LittleEndian.PutUint32(w[4:], uint32(len(w)-8))
	binary.LittleEndian.PutUint32(w[24:], sampleRate)
	binary.LittleEndian.PutUint32(w[28:], 2*sampleRate)
	binary.LittleEndian.PutUint16(w[32:], 2)
	binary.LittleEndian.PutUint16(w[34:], 16)
	copy(w[36:], "data")
	binary.LittleEndian.PutUint32(w[40:], uint32(len(w)-waveHeaderSize))
	file, err := os.CreateTemp(filepath.Dir(path), ".phonon-*.wav")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(w); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
