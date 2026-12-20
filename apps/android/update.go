package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"libreshelf-android/internal/platformandroid"
	"libreshelf/web"
)

func (a *mobileApp) chooseEmail() {
	setup := a.setup
	if setup == nil {
		return
	}
	go func() {
		email, err := platformandroid.GoogleEmail(a.ctx)
		setup.Update(func() {
			if a.setup != setup || a.credentials.Invite == "" {
				return
			}
			if err != nil {
				a.message = "Введите адрес почты вручную."
			} else if email != "" {
				a.credentials.Email = email
				if name, _, ok := strings.Cut(email, "@"); ok && a.credentials.Nickname == "" {
					a.credentials.Nickname = name
				}
			}
		})
	}()
}

type androidUpdate struct {
	apk    string
	client *http.Client
	build  web.AndroidPackage
}

const androidUpdateCheckTimeout = 6 * time.Second

type androidUpdateProgress struct {
	Stage    string `json:"stage"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Attempt  int64  `json:"attempt"`
	Error    string `json:"error"`
	Code     string `json:"code,omitempty"`
}

func (s *readerSession) currentUpdateProgress() androidUpdateProgress {
	if progress := s.apkProgress.Load(); progress != nil {
		return *progress
	}
	return androidUpdateProgress{Stage: "idle"}
}

func (s *readerSession) updateProgressStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	offlineJSON(w, http.StatusOK, s.currentUpdateProgress())
}

func (s *readerSession) publishUpdate(progress androidUpdateProgress) {
	s.apkProgress.Store(&progress)
}

func (s *readerSession) beginUpdate() androidUpdateProgress {
	progress := androidUpdateProgress{Stage: "checking", Attempt: s.currentUpdateProgress().Attempt + 1}
	s.publishUpdate(progress)
	return progress
}

func (s *readerSession) updateSource() *url.URL {
	if s.pair.origin != nil {
		return s.pair.origin
	}
	return s.discoveredAPK.Load()
}

func (s *readerSession) updateInfo(ctx context.Context, installedVersion func(context.Context) (int64, error)) (androidUpdate, error) {
	version, err := installedVersion(ctx)
	if err != nil || version < 1 {
		return androidUpdate{}, errors.New("Не удалось определить установленную версию Foliowake")
	}
	var lanErr error
	if origin := s.updateSource(); origin != nil {
		target := url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: web.AndroidUpdatePath}
		lanCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		build, err := updateManifest(lanCtx, s.client, target.String())
		cancel()
		if err == nil && build.Code > version {
			target.Path = web.AndroidPackagePath
			return androidUpdate{apk: target.String(), client: s.client, build: build}, nil
		}
		lanErr = err
	}
	if s.githubUpdates != nil {
		return githubUpdate(ctx, s.githubUpdates, version)
	}
	return androidUpdate{}, lanErr
}

func updateManifest(ctx context.Context, client *http.Client, address string) (web.AndroidPackage, error) {
	var build web.AndroidPackage
	status, err := updateJSON(ctx, client, address, &build, 4096)
	if err != nil || status != http.StatusOK {
		return web.AndroidPackage{}, err
	}
	if !build.Valid() {
		return web.AndroidPackage{}, errors.New("Сервер вернул некорректное описание обновления")
	}
	return build, nil
}

func updateJSON(ctx context.Context, client *http.Client, address string, target any, limit int64) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, errors.New("Не удалось подготовить проверку обновления")
	}
	req.Header.Set("Accept", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return 0, errors.New("Сервер обновлений недоступен. Повторите проверку позже")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusNoContent {
		return response.StatusCode, nil
	}
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, errors.New("Сервер не смог проверить обновление. Повторите проверку позже")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit || json.Unmarshal(data, target) != nil {
		return response.StatusCode, errors.New("Сервер вернул некорректное описание обновления")
	}
	return response.StatusCode, nil
}

func (s *readerSession) updateStatus(w http.ResponseWriter, r *http.Request) {
	s.serveUpdateStatus(w, r, platformandroid.Version)
}

func (s *readerSession) serveUpdateStatus(w http.ResponseWriter, r *http.Request, installedVersion func(context.Context) (int64, error)) {
	ctx, cancel := context.WithTimeout(r.Context(), androidUpdateCheckTimeout)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	update, err := s.updateInfo(ctx, installedVersion)
	switch {
	case err != nil:
		offlineError(w, http.StatusServiceUnavailable, "update_unavailable", err.Error())
	case update.apk == "":
		w.WriteHeader(http.StatusNoContent)
	default:
		// Данные проверки и адрес сервера используются только нативным установщиком.
		offlineJSON(w, http.StatusOK, map[string]any{"version": update.build.Version, "changes": update.build.Changes})
	}
}

func (a *mobileApp) installUpdate(version string) {
	if a.updating || a.session == nil {
		return
	}
	a.updating = true
	session := a.session
	progress := session.beginUpdate()
	file := filepath.Join(a.dataDir, "verified-update.apk")
	go func() {
		terminal := session.runUpdate(file, version, progress, platformandroid.Version, platformandroid.InstallUpdate)
		mygo.RunOnMain(func() {
			a.updating = false
			session.publishUpdate(terminal)
		})
	}()
}

func (s *readerSession) runUpdate(file, version string, progress androidUpdateProgress, installedVersion func(context.Context) (int64, error), install func(context.Context, string) error) androidUpdateProgress {
	ctx, cancel := context.WithTimeout(s.ctx, androidUpdateCheckTimeout)
	update, err := s.updateInfo(ctx, installedVersion)
	cancel()
	if err == nil && (update.apk == "" || version != "" && update.build.Version != version) {
		err = errors.New("Обновление сейчас недоступно. Проверьте наличие новой версии ещё раз")
	}
	if err == nil {
		ctx, cancel = context.WithTimeout(s.ctx, 4*time.Minute)
		defer cancel()
		if err = s.downloadUpdate(ctx, update, file, &progress); err == nil {
			progress.Stage = "installing"
			s.publishUpdate(progress)
			err = install(ctx, file)
		}
	}
	if err != nil {
		progress.Stage, progress.Error, progress.Code = "error", err.Error(), "update_unavailable"
	} else {
		progress.Stage = "handed_off"
	}
	return progress
}

type updateProgressWriter struct {
	session  *readerSession
	progress *androidUpdateProgress
}

func (w updateProgressWriter) Write(p []byte) (int, error) {
	w.progress.Received += int64(len(p))
	w.session.publishUpdate(*w.progress)
	return len(p), nil
}

func (s *readerSession) downloadUpdate(ctx context.Context, update androidUpdate, destination string, progress *androidUpdateProgress) error {
	build := update.build
	if update.apk == "" || update.client == nil || !build.Valid() {
		return errors.New("Сервер вернул некорректное описание обновления")
	}
	progress.Stage, progress.Total = "downloading", build.Size
	s.publishUpdate(*progress)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, update.apk, nil)
	if err != nil {
		return err
	}
	response, err := update.client.Do(req)
	if err != nil {
		return errors.New("Не удалось скачать обновление. Проверьте подключение")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength != -1 && response.ContentLength != build.Size {
		return errors.New("Сервер изменил сборку. Проверьте наличие обновления ещё раз")
	}
	part, err := os.CreateTemp(filepath.Dir(destination), ".apk-*")
	saveErr := errors.New("Не удалось сохранить установщик. Проверьте свободное место на устройстве")
	if err != nil {
		return saveErr
	}
	defer os.Remove(part.Name())
	digest := sha256.New()
	length, err := io.Copy(io.MultiWriter(part, digest, updateProgressWriter{s, progress}), io.LimitReader(response.Body, build.Size+1))
	if err != nil {
		_ = part.Close()
		return errors.New("Загрузка обновления прервалась. Проверьте подключение и свободное место")
	}
	progress.Stage = "verifying"
	s.publishUpdate(*progress)
	if length != build.Size || hex.EncodeToString(digest.Sum(nil)) != strings.ToLower(build.SHA256) {
		_ = part.Close()
		return errors.New("Файл обновления скачан не полностью или изменился на сервере")
	}
	if errors.Join(part.Sync(), part.Close()) != nil {
		return saveErr
	}
	if err := os.Rename(part.Name(), destination); err != nil {
		return saveErr
	}
	return nil
}
