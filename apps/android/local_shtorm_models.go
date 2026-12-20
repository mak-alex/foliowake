package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	shtormAssetHost          = "https://huggingface.co/"
	shtormDictionaryRevision = "b78ae5ea1e62beaf138bed1865cd8c3b0b5ca855"
	shtormDownloadLimit      = 30 * time.Minute
)

type localShtormPack struct {
	mode, label, revision, weights, voice string
}

// Ревизии и контрольные суммы соответствуют установщику настольных моделей scripts/install-shtorm.py.
var localShtormPacks = []localShtormPack{
	{"slow", "Shtorm Slow Q8", "2b7abadf0413eaf49d908bfa5c081c921efac30a", "f94de90cf287ba30e4735d25295f4ec6f8580b74e961087b00b07d9fda520ed5", "b3d3c78f42785bae7af21e11738acba34bf0f2327790a94a38f98f9e80daa117"},
	{"fast", "Shtorm Fast Q8", "2369d8ca3d80b56e9e4a2c37f4efb44b4bf89e9c", "f10a1a33e88109472221ce01862fa001bfd55069d15dbfd237f994dea4796072", "5161cfe6bb24082902651de53761c66f48f4c1ba942aa734125a73a26743f967"},
}

type localShtormAsset struct {
	url, path, digest string
	size              int64
}

func (p localShtormPack) voiceID() string { return "shtorm-" + p.mode + "-q8:default" }

func (p localShtormPack) paths(root string) (model, dictionary string) {
	return filepath.Join(root, "shtorm-"+p.mode+"-q8-"+p.revision), filepath.Join(root, "ruaccent-"+shtormDictionaryRevision)
}

func (p localShtormPack) assets(root string) []localShtormAsset {
	model, dictionary := p.paths(root)
	modelURL := shtormAssetHost + "kvark128/PocketTTS-RU-" + p.mode + "-phonon/resolve/" + p.revision + "/"
	dictionaryURL := shtormAssetHost + "ruaccent/accentuator/resolve/" + shtormDictionaryRevision + "/dictionary/"
	return []localShtormAsset{
		{modelURL + "config.json", filepath.Join(model, "config.json"), "1d18f271f05d9f8093be7b9dcab3810573a56265775e84c57d480f905fb88644", 1159},
		{modelURL + "tokenizer.json", filepath.Join(model, "tokenizer.json"), "47c5f91ceae4a6a1c411c5ff1a1f03bd50ef9f763f74e9fcd8ab804bb6b1c2cd", 405108},
		{modelURL + "default-voice.safetensors", filepath.Join(model, "default-voice.safetensors"), p.voice, 512120},
		{dictionaryURL + "accents.json.gz", filepath.Join(dictionary, "accents.json.gz"), "aa460ebba90de00fbbf3d41d121961f605b98667e45efb7920f127473b15515e", 20954156},
		{dictionaryURL + "yo_words.json.gz", filepath.Join(dictionary, "yo_words.json.gz"), "a19fa89a964a0691d9fe4ee384783e3934904891843d8f59a1c480d67947a82a", 548914},
		{dictionaryURL + "omographs.json.gz", filepath.Join(dictionary, "omographs.json.gz"), "04a9e81c68d65f65ba493fe0110f99e79087548c2beeec3032e2b66e28706f36", 219047},
		{modelURL + "model.q8.gguf", filepath.Join(model, "model.q8.gguf"), p.weights, 216252128},
	}
}

func (asset localShtormAsset) installed() bool {
	info, err := os.Lstat(asset.path)
	return err == nil && info.Mode().IsRegular() && info.Size() == asset.size
}

type localShtormModelStatus struct {
	Voice string `json:"voice"`
	Label string `json:"label"`
	State string `json:"state"`
	Bytes int64  `json:"bytes"`
	Total int64  `json:"total"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

type localShtormDownload struct {
	model string
	bytes atomic.Int64
}

type localShtormDownloads struct {
	client   *http.Client
	mu       sync.Mutex
	active   *localShtormDownload
	failures map[string]string
}

var errLocalShtormBusy = errors.New("На устройстве уже загружается другая модель")

var shtormDownloads = localShtormDownloads{
	client: &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			host := req.URL.Hostname()
			if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" ||
				(host != "huggingface.co" && !strings.HasSuffix(host, ".huggingface.co") && !strings.HasSuffix(host, ".hf.co")) {
				return errors.New("недопустимый адрес загрузки модели")
			}
			return nil
		},
	},
	failures: make(map[string]string),
}

func (s *readerSession) localShtormRoot() string {
	// Каталог моделей расположен рядом с offline, поскольку не содержит данных профиля.
	return filepath.Join(filepath.Dir(filepath.Dir(s.local.dir)), "narration", "shtorm")
}

func shtormAssetProgress(assets []localShtormAsset) (installed, total int64) {
	for _, asset := range assets {
		total += asset.size
		if asset.installed() {
			installed += asset.size
		}
	}
	return installed, total
}

func (s *readerSession) localShtormModel(voiceID string) (modelDir, dictionaryDir string, ok bool) {
	if s.local == nil {
		return "", "", false
	}
	root := s.localShtormRoot()
	for _, pack := range localShtormPacks {
		if voiceID == pack.voiceID() {
			if installed, total := shtormAssetProgress(pack.assets(root)); installed == total {
				modelDir, dictionaryDir = pack.paths(root)
				return modelDir, dictionaryDir, true
			}
			break
		}
	}
	return "", "", false
}

func (s *readerSession) localShtormStatus() []localShtormModelStatus {
	root := s.localShtormRoot()
	models := make([]localShtormModelStatus, 0, len(localShtormPacks))
	for _, pack := range localShtormPacks {
		model, _ := pack.paths(root)
		status := shtormDownloads.status(model, pack.assets(root))
		status.Voice = pack.voiceID()
		status.Label = pack.label
		models = append(models, status)
	}
	return models
}

func (s *readerSession) localShtormModelsHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.local == nil {
		offlineError(w, http.StatusServiceUnavailable, "model_unavailable", "Хранилище моделей недоступно")
		return
	}
	if r.Method == http.MethodGet {
		offlineJSON(w, http.StatusOK, map[string]any{"models": s.localShtormStatus()})
		return
	}
	if r.Header.Get("X-LibreShelf-Client") != "android" {
		offlineError(w, http.StatusForbidden, "model_forbidden", "Загрузка модели доступна из приложения")
		return
	}
	var input struct {
		Voice string `json:"voice"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	d.DisallowUnknownFields()
	if d.Decode(&input) == nil && d.Decode(new(any)) == io.EOF {
		for _, pack := range localShtormPacks {
			if input.Voice == pack.voiceID() {
				root := s.localShtormRoot()
				model, _ := pack.paths(root)
				if err := shtormDownloads.start(r.Context(), model, pack.assets(root)); err != nil {
					offlineError(w, http.StatusConflict, "model_busy", err.Error())
					return
				}
				offlineJSON(w, http.StatusAccepted, map[string]any{"models": s.localShtormStatus()})
				return
			}
		}
	}
	offlineError(w, http.StatusBadRequest, "model_invalid", "Выберите доступную модель Shtorm")
}

func (downloads *localShtormDownloads) status(model string, assets []localShtormAsset) localShtormModelStatus {
	downloads.mu.Lock()
	defer downloads.mu.Unlock()
	installed, total := shtormAssetProgress(assets)
	result := localShtormModelStatus{State: "missing", Bytes: installed, Total: total}
	switch {
	case downloads.active != nil && downloads.active.model == model:
		result.State, result.Bytes = "downloading", min(total, downloads.active.bytes.Load())
	case installed == total:
		result.State = "ready"
	case downloads.failures[model] != "":
		result.State, result.Error, result.Code = "error", downloads.failures[model], "model_install_failed"
	}
	return result
}

func (downloads *localShtormDownloads) start(ctx context.Context, model string, assets []localShtormAsset) error {
	downloads.mu.Lock()
	defer downloads.mu.Unlock()
	installed, total := shtormAssetProgress(assets)
	if installed == total || downloads.active != nil && downloads.active.model == model {
		return nil
	}
	if downloads.active != nil {
		return errLocalShtormBusy
	}
	delete(downloads.failures, model)
	job := &localShtormDownload{model: model}
	job.bytes.Store(installed)
	downloads.active = job
	go func() {
		// Загрузка пакета ограничена по времени и продолжается при смене профиля.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shtormDownloadLimit)
		defer cancel()
		var err error
		for _, asset := range assets {
			if !asset.installed() {
				err = downloads.fetch(ctx, asset, job)
				if err != nil {
					break
				}
			}
		}
		downloads.mu.Lock()
		downloads.active = nil
		if err != nil {
			downloads.failures[model] = fmt.Sprintf("Не удалось установить модель. %s", err)
		}
		downloads.mu.Unlock()
	}()
	return nil
}

func (job *localShtormDownload) Write(p []byte) (int, error) {
	job.bytes.Add(int64(len(p)))
	return len(p), nil
}

func (downloads *localShtormDownloads) fetch(ctx context.Context, asset localShtormAsset, job *localShtormDownload) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.url, nil)
	if err != nil {
		return errors.New("Некорректный адрес файла модели")
	}
	req.Header.Set("Accept-Encoding", "identity")
	response, err := downloads.client.Do(req)
	if err != nil {
		return errors.New("Проверьте подключение к интернету и повторите загрузку")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Источник модели вернул HTTP %d", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != asset.size {
		return errors.New("Размер файла модели не совпал")
	}
	if err := os.MkdirAll(filepath.Dir(asset.path), 0700); err != nil {
		return errors.New("Проверьте свободное место на устройстве")
	}
	staging := asset.path + ".pending"
	if err := os.Remove(staging); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("Не удалось обновить временный файл модели")
	}
	f, err := os.OpenFile(staging, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("Не удалось создать файл модели")
	}
	defer os.Remove(staging)
	defer f.Close()
	digest := sha256.New()
	count, err := io.Copy(io.MultiWriter(f, digest, job), io.LimitReader(response.Body, asset.size+1))
	if err != nil {
		return errors.New("Загрузка прервалась. Проверьте интернет и свободное место на устройстве")
	}
	if count != asset.size || hex.EncodeToString(digest.Sum(nil)) != asset.digest {
		return errors.New("Контрольная сумма или размер файла модели не совпали")
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return errors.New("Не удалось сохранить модель на устройстве")
	}
	if err := os.Rename(staging, asset.path); err != nil {
		return errors.New("Не удалось сохранить проверенный файл модели")
	}
	return nil
}
