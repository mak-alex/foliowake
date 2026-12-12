// Package narration озвучивает фрагменты публикаций локальными нейросетевыми моделями.
package narration

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"libreshelf/cache"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxCharacters = 480
	maxAudioBytes = 3 << 20
)

var (
	ErrUnavailable = errors.New("модель озвучивания не установлена на сервере LibreShelf")
	ErrVoice       = errors.New("неизвестный голос озвучивания")
	ErrBusy        = errors.New("озвучивание занято; повторите через несколько секунд")
	ErrSynthesis   = errors.New("локальная модель не смогла озвучить фрагмент")
)

//go:embed synthesize.py
var program string

type Voice struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Language string `json:"language"`
	Model    string `json:"model"`
	Gender   string `json:"gender,omitempty"`
}

type model struct {
	key, name, artifact string
	voices              []string
}

var models = []model{
	{"mini", "KittenTTS 2 Mini", "kitten_tts_2_mini.onnx", []string{"Anastasia", "Natasha", "Dmitri", "Ivan"}},
	{"nano", "KittenTTS 2 Nano", "kitten_tts_2_nano_ru_int4.onnx", []string{"Olga", "Tatiana", "Sergei", "Alexei"}},
}

type clip struct {
	key   [32]byte
	audio []byte
	mime  string
}

type Engine struct {
	root    string
	ctx     context.Context
	cancel  context.CancelFunc
	queue   chan struct{}
	turn    chan struct{}
	process *worker
	clips   []clip
	cache   *cache.Disk
	ffmpeg  string
}

func New(ctx context.Context, dataDir string) *Engine {
	root := filepath.Join(dataDir, "narration")
	if installed := os.Getenv("LIBRESHELF_NARRATION_DIR"); installed != "" {
		root = installed
	}
	ctx, cancel := context.WithCancel(ctx)
	e := &Engine{root: root, ctx: ctx, cancel: cancel, queue: make(chan struct{}, 6), turn: make(chan struct{}, 1)}
	e.ffmpeg, _ = exec.LookPath("ffmpeg")
	if e.ffmpeg != "" {
		e.cache, _ = cache.New(cache.Options{Dir: filepath.Join(dataDir, "cache", "narration"), MaxBytes: 128 << 20})
	}
	return e
}

func (e *Engine) python() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(e.root, "runtime", "Scripts", "python.exe")
	}
	return filepath.Join(e.root, "runtime", "bin", "python")
}

func (e *Engine) Voices() []Voice {
	available := []Voice{}
	for _, installed := range e.providers() {
		available = append(available, installed.Voices...)
	}
	return append(available, e.kittenVoices()...)
}

func (e *Engine) kittenVoices() []Voice {
	available := []Voice{}
	if !installedFile(e.python()) {
		return available
	}
	for _, model := range models {
		if !installedFile(filepath.Join(e.root, model.key, model.artifact)) ||
			!installedFile(filepath.Join(e.root, model.key, "voices_ru.npz")) ||
			!installedFile(filepath.Join(e.root, model.key, "config.json")) ||
			!installedFile(filepath.Join(e.root, model.key, "vocab.json")) {
			continue
		}
		for _, name := range model.voices {
			available = append(available, Voice{ID: model.key + ":" + name, Label: name, Language: "ru", Model: model.name})
		}
		if model.key == "mini" && installedFile(filepath.Join(e.root, "mini", "english.ready")) {
			for _, name := range []string{"Eleanor", "Martha", "Otis", "Vincent"} {
				available = append(available, Voice{ID: "mini:" + name, Label: name, Language: "en", Model: model.name})
			}
		}
	}
	return available
}

func installedFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (e *Engine) Close() {
	e.cancel()
	e.turn <- struct{}{}
	e.stopWorker()
	if e.cache != nil {
		_ = e.cache.Close()
	}
	<-e.turn
}

func (e *Engine) Synthesize(ctx context.Context, voice string, passage Passage, opus bool) ([]byte, string, error) {
	if length := utf8.RuneCountInString(passage.Text); length > MaxCharacters || strings.TrimSpace(passage.Text) == "" {
		return nil, "", ErrSynthesis
	}
	options := e.providers()
	if kittens := e.kittenVoices(); len(kittens) > 0 {
		options = append(options, provider{key: "kitten-v1", Voices: kittens})
	}
	if len(options) == 0 {
		return nil, "", ErrUnavailable
	}
	var chosen Voice
	var selected provider
	for _, installed := range options {
		for _, item := range installed.Voices {
			if item.ID == voice || voice == "" && chosen.ID == "" {
				chosen, selected = item, installed
			}
		}
	}
	if chosen.ID == "" {
		return nil, "", ErrVoice
	}
	plan := narrationPlan(passage, chosen.Language)
	if len(plan) == 0 {
		return nil, "", ErrSynthesis
	}
	opus = opus && e.ffmpeg != ""
	type keyParts struct {
		Voice string
		Plan  []utterance
		Opus  bool
	}
	rawKey, _ := json.Marshal(keyParts{chosen.ID, plan, opus})
	key := sha256.Sum256(append([]byte("passage-v1\n"+selected.key+"\n"), rawKey...))
	cacheKey := fmt.Sprintf("%x", key)
	if opus && e.cache != nil {
		if audio, mime, err := e.cache.Get(ctx, cacheKey); err == nil {
			return audio, mime, nil
		}
	}
	select {
	case e.queue <- struct{}{}:
		defer func() { <-e.queue }()
	default:
		return nil, "", ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case <-e.ctx.Done():
		return nil, "", e.ctx.Err()
	case e.turn <- struct{}{}:
		defer func() { <-e.turn }()
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	for _, item := range e.clips {
		if item.key == key {
			return item.audio, item.mime, nil
		}
	}
	if e.process != nil && e.process.key != selected.key {
		e.stopWorker()
	}
	if e.process == nil {
		if err := e.startWorker(selected); err != nil {
			return nil, "", ErrUnavailable
		}
	}
	worker := e.process
	stop := context.AfterFunc(ctx, func() { _ = worker.command.Process.Kill() })
	audio, err := worker.readPassage(chosen, selected.Voices, plan)
	if !stop() || err != nil {
		e.stopWorker()
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		return nil, "", ErrSynthesis
	}
	if len(audio) == 0 {
		return nil, "", ErrSynthesis
	}
	mime := "audio/wav"
	if opus {
		if compressed, err := encodeOpus(ctx, e.ffmpeg, audio); err == nil && len(compressed) > 4 && string(compressed[:4]) == "OggS" {
			audio, mime = compressed, "audio/ogg"
			if e.cache != nil {
				_, _ = e.cache.Put(ctx, cacheKey, audio, mime)
			}
		}
	}
	if len(e.clips) == 12 {
		copy(e.clips, e.clips[1:])
		e.clips = e.clips[:11]
	}
	e.clips = append(e.clips, clip{key, audio, mime})
	return audio, mime, nil
}

type worker struct {
	command *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
	key     string
}

func (e *Engine) startWorker(selected provider) error {
	path, args := selected.Command, selected.Args
	if path == "" {
		path, args = e.python(), []string{"-I", "-u", "-c", program, e.root}
	}
	command := exec.CommandContext(e.ctx, path, args...)
	command.Env = append(os.Environ(), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1", "OMP_NUM_THREADS=2", "OPENBLAS_NUM_THREADS=2")
	input, err := command.StdinPipe()
	if err != nil {
		return err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	e.process = &worker{command, input, bufio.NewReader(output), selected.key}
	return nil
}

func (e *Engine) stopWorker() {
	if e.process == nil {
		return
	}
	_ = e.process.input.Close()
	_ = e.process.command.Process.Kill()
	_ = e.process.command.Wait()
	e.process = nil
}

func (w *worker) synthesize(voice, language, text string) ([]byte, error) {
	if err := json.NewEncoder(w.input).Encode(map[string]string{"voice": voice, "language": language, "text": text}); err != nil {
		return nil, err
	}
	var size uint32
	if err := binary.Read(w.output, binary.BigEndian, &size); err != nil {
		return nil, err
	}
	if size > maxAudioBytes || size > 0 && size < 44 {
		return nil, ErrSynthesis
	}
	audio := make([]byte, size)
	if _, err := io.ReadFull(w.output, audio); err != nil {
		return nil, err
	}
	if size > 0 && (string(audio[:4]) != "RIFF" || string(audio[8:12]) != "WAVE") {
		return nil, ErrSynthesis
	}
	return audio, nil
}
