package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"libreshelf/narration"
)

type sample struct {
	Voice    string `json:"voice"`
	Run      int    `json:"run"`
	ID       string `json:"id"`
	ReadyMS  int64  `json:"clip_ready_ms"`
	RepeatUS int64  `json:"cached_repeat_us"`
	OnsetMS  int    `json:"pcm_onset_ms"`
	PausesMS []int  `json:"pcm_internal_pauses_ms"`
	Error    string `json:"error,omitempty"`
}

func main() {
	if len(os.Args) != 3 {
		log.Fatal("использование: go run ./narration/testdata/measure.go КАТАЛОГ_ОЗВУЧКИ НОВЫЙ_КАТАЛОГ_РЕЗУЛЬТАТОВ")
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		log.Fatal(err)
	}
}

func run(assets, output string) error {
	ctx := context.Background()
	input, err := os.ReadFile("narration/testdata/russian_utterances.json")
	if err != nil {
		return err
	}
	var phrases []struct{ ID, Text string }
	if err := json.Unmarshal(input, &phrases); err != nil {
		return err
	}
	if len(phrases) == 0 {
		return errors.New("нет фраз для проверки")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	if err := os.Setenv("LIBRESHELF_NARRATION_DIR", assets); err != nil {
		return err
	}
	if err := os.Mkdir(output, 0700); err != nil {
		return err
	}
	voices := [2]string{"shtorm-fast-q8", "shtorm-slow-q8"}
	report := json.NewEncoder(os.Stdout)
	failures := 0
	for index := 0; index < 3; index++ {
		for offset := range voices {
			voice := voices[(index+offset)%len(voices)]
			root := filepath.Join(output, fmt.Sprintf("%d-%s", index+1, voice))
			if err := os.Mkdir(root, 0700); err != nil {
				return err
			}
			engine := narration.New(ctx, root)
			for _, phrase := range phrases {
				result := sample{Voice: voice, Run: index + 1, ID: phrase.ID}
				if err := result.measure(ctx, engine, ffmpeg, root, phrase.Text); err != nil {
					result.Error = err.Error()
					failures++
				}
				if err := report.Encode(result); err != nil {
					engine.Close()
					return err
				}
			}
			engine.Close()
		}
	}
	if failures != 0 {
		return fmt.Errorf("фраз с ошибками: %d", failures)
	}
	return nil
}

func (s *sample) measure(ctx context.Context, engine *narration.Engine, ffmpeg, output, text string) error {
	passage := narration.Passage{Text: text}
	voice := s.Voice + ":default"
	start := time.Now()
	clip, mime, err := engine.Synthesize(ctx, voice, passage, true)
	s.ReadyMS = time.Since(start).Milliseconds()
	if err != nil {
		return err
	}
	if mime != "audio/ogg" {
		return fmt.Errorf("ожидался Opus, получен %s", mime)
	}
	start = time.Now()
	repeat, _, err := engine.Synthesize(ctx, voice, passage, true)
	s.RepeatUS = time.Since(start).Microseconds()
	if err != nil {
		return err
	}
	if !bytes.Equal(clip, repeat) {
		return errors.New("байты клипа при повторе изменились")
	}
	if err := os.WriteFile(filepath.Join(output, s.ID+".ogg"), clip, 0600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", "pipe:0", "-ac", "1", "-ar", "48000", "-f", "s16le", "pipe:1")
	cmd.Stdin = bytes.NewReader(clip)
	pcm, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("декодирование Opus: %w", err)
	}
	s.OnsetMS, s.PausesMS = measurePCM(pcm)
	if s.OnsetMS < 0 {
		return errors.New("в PCM нет сигнала выше порога")
	}
	return nil
}

func measurePCM(pcm []byte) (int, []int) {
	const samples = 480   // 10 ms at 48 kHz.
	const threshold = 260 // -42 dBFS for signed 16-bit samples.
	onset, previous := -1, -1
	pauses := []int{}
	for offset := 0; offset+2*samples <= len(pcm); offset += 2 * samples {
		var energy int64
		for i := offset; i < offset+2*samples; i += 2 {
			value := int64(int16(binary.LittleEndian.Uint16(pcm[i:])))
			energy += value * value
		}
		if energy < samples*threshold*threshold {
			continue
		}
		window := offset / (2 * samples)
		if onset < 0 {
			onset = window * 10
		}
		if previous >= 0 && window-previous-1 >= 16 {
			pauses = append(pauses, (window-previous-1)*10)
		}
		previous = window
	}
	return onset, pauses
}
