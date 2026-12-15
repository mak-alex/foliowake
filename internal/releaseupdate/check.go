// Package releaseupdate проверяет стабильные переносимые выпуски Foliowake.
package releaseupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	repository = "mak-alex/foliowake"
	latestURL  = "https://api.github.com/repos/" + repository + "/releases/latest"
	releases   = "https://github.com/" + repository + "/releases"
	maxReply   = 256 << 10
)

var (
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	digestPattern  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

type Package struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string
}

type Result struct {
	Version string
	URL     string
	Notes   string
	Newer   bool
	Package *Package
}

// Check получает сведения о выпуске через GitHub без обращения к локальному профилю.
func Check(ctx context.Context, current string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return check(ctx, client, current, currentPackageTarget())
}

func currentPackageTarget() string {
	var goarm string
	if runtime.GOARCH == "arm" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, item := range info.Settings {
				if item.Key == "GOARM" {
					goarm = item.Value
					break
				}
			}
		}
	}
	return packageTarget(runtime.GOOS, runtime.GOARCH, goarm)
}

func packageTarget(goos, arch, goarm string) string {
	target := goos + "-" + arch
	switch target {
	case "darwin-arm64", "linux-386", "linux-amd64", "linux-arm64", "windows-386", "windows-amd64", "windows-arm64":
		return target
	case "linux-arm":
		level, _, _ := strings.Cut(goarm, ",")
		if level == "7" {
			return "linux-armv7"
		}
	}
	return ""
}

func releaseVersion(version string) ([3]uint64, bool) {
	var components [3]uint64
	if len(version) > 62 || !versionPattern.MatchString(version) {
		return components, false
	}
	for index, component := range strings.Split(version, ".") {
		value, err := strconv.ParseUint(component, 10, 64)
		if err != nil {
			return components, false
		}
		components[index] = value
	}
	return components, true
}

func newer(candidate, installed [3]uint64) bool {
	for index, component := range candidate {
		if component != installed[index] {
			return component > installed[index]
		}
	}
	return false
}

func check(ctx context.Context, client *http.Client, current, target string) (Result, error) {
	installed, ok := releaseVersion(current)
	if !ok {
		return Result{}, errors.New("некорректная установленная версия Foliowake")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	response, err := client.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("не удалось подключиться к GitHub для проверки обновлений: %w", err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return checkPublishedRelease(ctx, client, installed, target)
	case http.StatusNotFound:
		return Result{}, errors.New("в GitHub пока нет стабильного выпуска Foliowake")
	default:
		return Result{}, fmt.Errorf("GitHub вернул HTTP %d при проверке обновлений", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReply+1))
	if err != nil {
		return Result{}, fmt.Errorf("не удалось прочитать сведения о выпуске GitHub: %w", err)
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Notes      string `json:"body"`
		Assets     []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			URL    string `json:"browser_download_url"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if len(body) > maxReply || json.Unmarshal(body, &release) != nil {
		return Result{}, errors.New("некорректные сведения о выпуске GitHub")
	}
	version, tagged := strings.CutPrefix(release.Tag, "v")
	released, valid := releaseVersion(version)
	if !tagged || !valid || release.Draft || release.Prerelease {
		return Result{}, errors.New("GitHub не вернул стабильный выпуск Foliowake")
	}
	result := Result{Version: version, URL: releases + "/tag/" + release.Tag, Newer: newer(released, installed)}
	if !result.Newer {
		return result, nil
	}
	result.Notes = cleanReleaseNotes(release.Notes)
	if target == "" {
		return result, nil
	}
	name, url := portablePackage(version, target)
	for _, asset := range release.Assets {
		if asset.Name != name || asset.State != "uploaded" {
			continue
		}
		if result.Package != nil || asset.URL != url || asset.Size <= 0 || !digestPattern.MatchString(asset.Digest) {
			return Result{}, errors.New("некорректные сведения о переносимом архиве GitHub")
		}
		result.Package = &Package{Name: name, URL: url, Size: asset.Size, SHA256: strings.TrimPrefix(asset.Digest, "sha256:")}
	}
	return result, nil
}

func cleanReleaseNotes(notes string) string {
	// Управляющие символы из описания не должны менять состояние терминала.
	return strings.TrimSpace(strings.Map(func(symbol rune) rune {
		if unicode.IsControl(symbol) && symbol != '\n' && symbol != '\t' {
			return -1
		}
		return symbol
	}, notes))
}

func portablePackage(version, target string) (name, url string) {
	name = "foliowake-" + version + "-" + target + ".zip"
	return name, releases + "/download/v" + version + "/" + name
}
