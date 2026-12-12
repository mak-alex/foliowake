package narration

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os/exec"
)

const maxPassageAudio = 12 << 20

func pcm16(wav []byte) ([]byte, int, error) {
	if len(wav) < 44 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, 0, ErrSynthesis
	}
	var format []byte
	for offset := 12; offset+8 <= len(wav); {
		id := string(wav[offset : offset+4])
		length := int(binary.LittleEndian.Uint32(wav[offset+4:]))
		offset += 8
		if length < 0 || length > len(wav)-offset {
			return nil, 0, ErrSynthesis
		}
		chunk := wav[offset : offset+length]
		switch id {
		case "fmt ":
			format = chunk
		case "data":
			if len(format) >= 16 && binary.LittleEndian.Uint16(format) == 1 &&
				binary.LittleEndian.Uint16(format[2:]) == 1 && binary.LittleEndian.Uint16(format[14:]) == 16 &&
				len(chunk) >= 2 && len(chunk)%2 == 0 {
				rate := int(binary.LittleEndian.Uint32(format[4:]))
				if rate >= 8000 && rate <= 48000 {
					return chunk, rate, nil
				}
			}
			return nil, 0, ErrSynthesis
		}
		offset += length + length%2
	}
	return nil, 0, ErrSynthesis
}

func appendSpeech(output, raw []byte, rate, pauseMS int) ([]byte, error) {
	var sum, peak float64
	last := 0
	for i := 0; i < len(raw); i += 2 {
		amplitude := math.Abs(float64(int16(binary.LittleEndian.Uint16(raw[i:]))))
		peak = max(peak, amplitude)
		if amplitude > 120 {
			last = i + 2
			sum += amplitude * amplitude
		}
	}
	if last == 0 {
		return nil, ErrSynthesis
	}
	// Учитывается тишина модели, поэтому повторная пауза не удлиняет каждую фразу.
	rest := pauseMS * rate * 2 / 1000
	rest -= rest % 2
	length := min(len(raw), last+rest)
	pause := max(0, last+rest-length)
	if len(output)+length+pause > maxPassageAudio-44 {
		return nil, ErrSynthesis
	}
	rms := math.Sqrt(sum / float64(last/2))
	gain := min(1.6, 28500/peak, max(0.65, 3800/max(rms, 1)))
	fade := min(rate/125, last/4)
	initial := len(output)
	output = append(output, raw[:length]...)
	for i := 0; i < length; i += 2 {
		sample := float64(int16(binary.LittleEndian.Uint16(raw[i:])))
		weight := 1.0
		if i/2 < fade {
			weight = float64(i/2) / float64(fade)
		}
		if (length-i)/2 <= fade {
			weight *= float64((length-i)/2) / float64(fade)
		}
		binary.LittleEndian.PutUint16(output[initial+i:], uint16(int16(sample*gain*weight)))
	}
	return append(output, make([]byte, pause)...), nil
}

func wavePCM(samples []byte, rate int) []byte {
	header := make([]byte, 44, 44+len(samples))
	copy(header, "RIFF")
	binary.LittleEndian.PutUint32(header[4:], uint32(len(samples)+36))
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], 1)
	binary.LittleEndian.PutUint32(header[24:], uint32(rate))
	binary.LittleEndian.PutUint32(header[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(header[32:], 2)
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], uint32(len(samples)))
	return append(header, samples...)
}

func encodeOpus(ctx context.Context, ffmpeg string, wav []byte) ([]byte, error) {
	if ffmpeg == "" {
		return nil, errors.New("кодировщик Opus не установлен")
	}
	command := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "wav", "-i", "pipe:0", "-map_metadata", "-1", "-c:a", "libopus", "-b:a", "48k", "-application", "audio", "-f", "ogg", "pipe:1")
	command.Stdin = bytes.NewReader(wav)
	return command.Output()
}

func (w *worker) readPassage(preferred Voice, available []Voice, plan []utterance) ([]byte, error) {
	var result []byte
	rate := 0
	for _, fragment := range plan {
		voice := narratorVoice(preferred, available, fragment)
		wav, err := w.synthesize(voice, preferred.Language, fragment.Text)
		if err != nil {
			return nil, err
		}
		pcm, sampleRate, err := pcm16(wav)
		if err != nil || rate != 0 && rate != sampleRate {
			return nil, ErrSynthesis
		}
		rate = sampleRate
		result, err = appendSpeech(result, pcm, rate, fragment.PauseMS)
		if err != nil {
			return nil, err
		}
	}
	return wavePCM(result, rate), nil
}
