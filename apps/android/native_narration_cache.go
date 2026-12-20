package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"libreshelf/narration"
)

const (
	nativeAudioLimit      = 16 << 20
	nativeAudioCacheLimit = 256 << 20
	nativeAudioCacheClips = 12000
)

var errOfflineNarrationMissing = errors.New("этот фрагмент озвучки не сохранён на устройстве; подготовьте главу при подключении к серверу")

type nativeNarrationVoice struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Language string `json:"language"`
	Model    string `json:"model"`
	OnDevice bool   `json:"on_device,omitempty"`
}

func (r nativeNarrationRequest) cacheVoice() nativeNarrationVoice {
	v := r.VoiceInfo
	if v.ID != r.Voice || len(v.Label) > 128 || len(v.Language) > 32 || len(v.Model) > 128 {
		v = nativeNarrationVoice{}
	}
	v.ID = r.Voice
	v.OnDevice = false
	if v.Label == "" {
		v.Label = v.ID
	}
	return v
}

type nativeAudioEntry struct {
	size int64
	used time.Time
}

func cacheDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (l *localLibrary) nativeAudioRoot() string {
	return filepath.Join(l.dir, "narration-opus-v1")
}

func (l *localLibrary) nativeAudioChapter(content string, chapter int) string {
	return filepath.Join(l.nativeAudioRoot(), cacheDigest(content), strconv.Itoa(chapter))
}

func (l *localLibrary) nativeAudioPath(voice string, phrase nativePhrase) string {
	p := phrase.position
	name := strconv.Itoa(p.Block) + "-" + strconv.Itoa(p.Offset) + "-" + strconv.Itoa(phrase.end)
	if !phrase.legacyAudio {
		if key := narration.ContextPronunciationKey(phrase.passage()); key != "" {
			name += "-" + key
		}
	}
	name += ".ogg"
	return filepath.Join(l.nativeAudioChapter(p.ContentID, p.Chapter), cacheDigest(voice), name)
}

func opusFragment(data []byte) bool {
	return bytes.HasPrefix(data, []byte("OggS")) && bytes.Contains(data[:min(128, len(data))], []byte("OpusHead"))
}

func (l *localLibrary) loadNativeAudioCache() error {
	if l.audioFiles != nil {
		return nil
	}
	l.audioFiles = map[string]nativeAudioEntry{}
	return filepath.WalkDir(l.nativeAudioRoot(), func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || entry.IsDir() {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".pending-") {
			return os.Remove(path)
		}
		if !strings.HasSuffix(entry.Name(), ".ogg") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			l.audioFiles[path] = nativeAudioEntry{info.Size(), info.ModTime()}
			l.audioBytes += info.Size()
		}
		return nil
	})
}

func removeEmptyAudioDirs(path string) {
	dir := filepath.Dir(path)
	files, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), ".ogg") {
			return
		}
	}
	_ = os.Remove(filepath.Join(dir, "voice.json"))
	_ = os.Remove(dir)
	_ = os.Remove(filepath.Dir(dir))
	_ = os.Remove(filepath.Dir(filepath.Dir(dir)))
}

func (l *localLibrary) removeNativeAudio(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l.audioBytes -= l.audioFiles[path].size
	delete(l.audioFiles, path)
	removeEmptyAudioDirs(path)
	return nil
}

func (l *localLibrary) saveNativeAudio(ctx context.Context, voice nativeNarrationVoice, phrase nativePhrase, data []byte) error {
	if voice.ID == "" || phrase.position.ContentID == "" || len(data) > nativeAudioLimit || !opusFragment(data) {
		return errors.New("сервер не вернул фрагмент Opus для сохранения")
	}
	l.audioMu.Lock()
	defer l.audioMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := l.loadNativeAudioCache(); err != nil {
		l.audioFiles, l.audioBytes = nil, 0
		return err
	}
	path := l.nativeAudioPath(voice.ID, phrase)
	if _, exists := l.audioFiles[path]; !exists {
		for l.audioBytes+int64(len(data)) > nativeAudioCacheLimit || len(l.audioFiles) >= nativeAudioCacheClips {
			if err := ctx.Err(); err != nil {
				return err
			}
			var oldest string
			for candidate, entry := range l.audioFiles {
				if oldest == "" || entry.used.Before(l.audioFiles[oldest].used) {
					oldest = candidate
				}
			}
			if err := l.removeNativeAudio(oldest); err != nil {
				return err
			}
		}
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		info, _ := json.Marshal(voice)
		if _, err := atomicOfflineFile(dir, "voice.json", bytes.NewReader(info), 4096); err != nil {
			removeEmptyAudioDirs(path)
			return err
		}
		size, err := atomicOfflineFile(dir, filepath.Base(path), bytes.NewReader(data), nativeAudioLimit)
		if err != nil {
			removeEmptyAudioDirs(path)
			return err
		}
		l.audioFiles[path] = nativeAudioEntry{size, time.Now()}
		l.audioBytes += size
	}
	return nil
}

func (l *localLibrary) nativeCachedVoices(content string, chapter int) []nativeNarrationVoice {
	voices := []nativeNarrationVoice{}
	l.audioMu.Lock()
	defer l.audioMu.Unlock()
	dir := l.nativeAudioChapter(content, chapter)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return voices
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		voiceDir := filepath.Join(dir, entry.Name())
		files, err := os.ReadDir(voiceDir)
		if err != nil || !slices.ContainsFunc(files, func(file fs.DirEntry) bool {
			return !file.IsDir() && strings.HasSuffix(file.Name(), ".ogg")
		}) {
			continue
		}
		file, err := os.Open(filepath.Join(voiceDir, "voice.json"))
		if err != nil {
			continue
		}
		var voice nativeNarrationVoice
		err = json.NewDecoder(io.LimitReader(file, 4096)).Decode(&voice)
		file.Close()
		if err == nil && voice.ID != "" && cacheDigest(voice.ID) == entry.Name() {
			voices = append(voices, voice)
		}
	}
	slices.SortFunc(voices, func(a, b nativeNarrationVoice) int { return strings.Compare(a.Label, b.Label) })
	return voices
}

func (l *localLibrary) cachedNativeAudio(voice string, phrase nativePhrase, stage string) (string, bool) {
	l.audioMu.Lock()
	defer l.audioMu.Unlock()
	cached, opened := l.openCachedNativeAudio(voice, phrase)
	if opened == nil {
		return "", false
	}
	defer opened.Close()
	if stage == "" {
		return "", true
	}
	name := rand.Text() + ".ogg"
	target := filepath.Join(stage, name)
	// Очередь плеера сохраняет свой файл при вытеснении копии из кеша.
	if os.Link(cached, target) == nil {
		return target, true
	}
	if _, err := atomicOfflineFile(stage, name, opened, nativeAudioLimit); err != nil {
		return "", false
	}
	return target, true
}

// Вызывающая сторона удерживает блокировку кеша до получения открытого файла.
func (l *localLibrary) openCachedNativeAudio(voice string, phrase nativePhrase) (string, *os.File) {
	cached := l.nativeAudioPath(voice, phrase)
	info, err := os.Stat(cached)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 8 || info.Size() > nativeAudioLimit {
		if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode().IsRegular() {
			_ = l.removeNativeAudio(cached)
		}
		return "", nil
	}
	opened, err := os.Open(cached)
	if err != nil {
		return "", nil
	}
	prefix := make([]byte, min(128, info.Size()))
	if _, err := io.ReadFull(opened, prefix); err != nil || !opusFragment(prefix) {
		opened.Close()
		_ = l.removeNativeAudio(cached)
		return "", nil
	}
	if _, err := opened.Seek(0, io.SeekStart); err != nil {
		opened.Close()
		return "", nil
	}
	if entry, ok := l.audioFiles[cached]; ok {
		entry.used = time.Now()
		l.audioFiles[cached] = entry
	}
	return cached, opened
}

func (s *readerSession) cachedNarrationAudio(ctx context.Context, voice string, phrase nativePhrase, stage string) (string, bool, error) {
	l := s.local
	if !s.compatibilityAudio || stage == "" {
		path, ok := l.cachedNativeAudio(voice, phrase, stage)
		return path, ok, nil
	}
	l.audioMu.Lock()
	cached, opened := l.openCachedNativeAudio(voice, phrase)
	l.audioMu.Unlock()
	if opened == nil {
		return "", false, nil
	}
	defer opened.Close()
	wave, err := nativeOpusWAV(ctx, opened)
	if errors.Is(err, errNativeOpus) {
		// Сбой старого фрагмента не должен препятствовать повторной загрузке или локальному синтезу.
		l.audioMu.Lock()
		if info, err := opened.Stat(); err == nil {
			if current, err := os.Stat(cached); err == nil && os.SameFile(info, current) {
				_ = l.removeNativeAudio(cached)
			}
		}
		l.audioMu.Unlock()
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	path, err := stageNativeAudio(stage, ".wav", wave)
	return path, err == nil, err
}

func (s *readerSession) nativeAudio(ctx context.Context, session string, voice nativeNarrationVoice, phrase nativePhrase, stage string) (string, error) {
	if path, ok, err := s.cachedNarrationAudio(ctx, voice.ID, phrase, stage); ok || err != nil {
		return path, err
	}
	if !s.online.Load() || s.pair.origin == nil {
		return "", errOfflineNarrationMissing
	}
	pos := phrase.position
	body, _ := json.Marshal(map[string]any{"chapter": pos.Chapter, "block": pos.Block, "start": pos.Offset, "end": phrase.end, "voice": voice.ID})
	ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	response, _, err := s.requestNarration(ctx, session, true, body, "audio/ogg, audio/wav")
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var remote struct{ Error, Code string }
		if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&remote) == nil {
			if response.StatusCode == http.StatusServiceUnavailable && remote.Code == "narration_unavailable" {
				return "", narration.ErrUnavailable
			}
			if remote.Error != "" {
				return "", errors.New(remote.Error)
			}
		}
		return "", errors.New("домашний сервер не смог продолжить озвучивание")
	}
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	suffix := ".wav"
	switch contentType {
	case "audio/wav", "audio/x-wav":
		if stage == "" {
			return "", errors.New("сервер вернул WAV; для подготовки главы нужен кодировщик Opus на сервере")
		}
	case "audio/ogg":
		suffix = ".ogg"
	default:
		return "", errors.New("сервер озвучки вернул неизвестный формат аудио")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, nativeAudioLimit+1))
	if err != nil || len(data) == 0 || len(data) > nativeAudioLimit {
		return "", errors.New("не удалось полностью получить фрагмент озвучки")
	}
	staged := data
	if suffix == ".ogg" {
		if !opusFragment(data) {
			return "", errors.New("сервер вернул фрагмент Ogg без звука Opus")
		}
		if stage != "" && s.compatibilityAudio {
			staged, err = nativeOpusWAV(ctx, bytes.NewReader(data))
			if err != nil {
				return "", err
			}
			suffix = ".wav"
		}
		actual := response.Header.Get(narration.ContextPronunciationHeader)
		if actual == "" {
			// Старые серверы не подтверждают контекстное произношение.
			phrase = phrase.legacyCachePhrase()
		} else if actual != narration.ContextPronunciationKey(phrase.passage()) {
			if stage == "" {
				return "", errors.New("настройки произношения сервера отличаются от устройства")
			}
			return stageNativeAudio(stage, suffix, staged)
		}
		if err := s.local.saveNativeAudio(ctx, voice, phrase, data); err != nil && stage == "" {
			return "", errors.New("не удалось сохранить фрагмент озвучки на устройстве")
		}
	}
	if stage == "" {
		return "", nil
	}
	return stageNativeAudio(stage, suffix, staged)
}

func stageNativeAudio(stage, suffix string, data []byte) (string, error) {
	name := rand.Text() + suffix
	if _, err := atomicOfflineFile(stage, name, bytes.NewReader(data), nativeAudioLimit); err != nil {
		return "", errors.New("не удалось сохранить фрагмент для воспроизведения")
	}
	return filepath.Join(stage, name), nil
}
