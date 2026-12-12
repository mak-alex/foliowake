package main

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const githubReleaseRepo = "mak-alex/foliowake"
const githubLatestRelease = "https://api.github.com/repos/" + githubReleaseRepo + "/releases/latest"
const githubReleases = "https://github.com/" + githubReleaseRepo + "/releases"
const githubReleaseDownloads = githubReleases + "/download/"

var githubReleaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Запросы к публичному выпуску используют системное доверие TLS и не получают данные домашней сессии.
var githubUpdateClient = &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) > 4 || req.URL.Scheme != "https" || req.URL.User != nil {
		return http.ErrUseLastResponse
	}
	switch req.URL.Host {
	case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return nil
	default:
		return http.ErrUseLastResponse
	}
}}

func githubUpdate(ctx context.Context, client *http.Client, installed int64) (androidUpdate, error) {
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"assets"`
	}
	status, err := updateJSON(ctx, client, githubLatestRelease, &release, 128<<10)
	switch status {
	case http.StatusForbidden, http.StatusTooManyRequests:
		release.Tag, err = githubLatestWebTag(ctx, client)
	case http.StatusOK:
	default:
		return androidUpdate{}, err
	}
	if err != nil || release.Draft || release.Prerelease || len(release.Tag) > 65 || !githubReleaseTag.MatchString(release.Tag) {
		return androidUpdate{}, err
	}
	version := release.Tag[1:]
	name := "foliowake-" + version + "-android.apk"
	if status == http.StatusOK {
		var apkReady, manifestReady bool
		for _, asset := range release.Assets {
			if asset.State != "uploaded" {
				continue
			}
			switch asset.Name {
			case name:
				apkReady = true
			case name + ".json":
				manifestReady = true
			}
		}
		if !apkReady || !manifestReady {
			return androidUpdate{}, nil
		}
	}
	apk := githubReleaseDownloads + release.Tag + "/" + name
	build, err := updateManifest(ctx, client, apk+".json")
	if err != nil {
		return androidUpdate{}, err
	}
	if build.Version != version {
		return androidUpdate{}, errors.New("Версия APK не совпадает с опубликованным выпуском GitHub")
	}
	if build.Code <= installed {
		return androidUpdate{}, nil
	}
	return androidUpdate{apk: apk, client: client, build: build}, nil
}

func githubLatestWebTag(ctx context.Context, client *http.Client) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, githubReleases+"/latest", nil)
	if err != nil {
		return "", err
	}
	// Метка выпуска читается из Location, поэтому переход по ссылке запрещён.
	noFollow := *client
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := noFollow.Do(request)
	if err != nil {
		return "", errors.New("Не удалось проверить стабильный выпуск GitHub")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		location := response.Header.Get("Location")
		if strings.HasPrefix(location, "/") {
			location = "https://github.com" + location
		}
		tag, ok := strings.CutPrefix(location, githubReleases+"/tag/")
		if ok && len(tag) <= 65 && githubReleaseTag.MatchString(tag) {
			return tag, nil
		}
	}
	return "", errors.New("GitHub не вернул адрес стабильного выпуска")
}
