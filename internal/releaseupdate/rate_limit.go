package releaseupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func checkPublishedRelease(ctx context.Context, client *http.Client, installed [3]uint64, target string) (Result, error) {
	web := *client
	web.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, releases+"/latest", nil)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Cache-Control", "no-cache")
	response, err := web.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("не удалось проверить стабильный выпуск GitHub: %w", err)
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return Result{}, fmt.Errorf("GitHub не вернул адрес стабильного выпуска. Список выпусков: %s", releases)
	}
	location := response.Header.Get("Location")
	if strings.HasPrefix(location, "/") {
		location = "https://github.com" + location
	}
	version, official := strings.CutPrefix(location, releases+"/tag/v")
	released, valid := releaseVersion(version)
	if !official || !valid {
		return Result{}, errors.New("GitHub вернул неожиданный адрес стабильного выпуска")
	}
	result := Result{Version: version, URL: location, Newer: newer(released, installed)}
	if !result.Newer {
		return result, nil
	}
	changelogURL := "https://raw.githubusercontent.com/" + repository + "/v" + version + "/CHANGELOG.md"
	changelog, err := publishedReleaseText(ctx, &web, changelogURL)
	if err != nil {
		return Result{}, err
	}
	result.Notes = notesForVersion(changelog, version)
	if target == "" {
		return result, nil
	}

	assets := *client
	assets.CheckRedirect = checkDownloadRedirect
	name, address := portablePackage(version, target)
	checksums, err := publishedReleaseText(ctx, &assets, releases+"/download/v"+version+"/SHA256SUMS")
	if err != nil {
		return Result{}, err
	}
	digest, err := releaseAssetDigest(checksums, name)
	if err != nil {
		return Result{}, err
	}
	if digest == "" {
		return result, nil
	}
	request, err = http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Accept-Encoding", "identity")
	response, err = assets.Do(request)
	if err != nil {
		return Result{}, publishedAssetError(ctx, err)
	}
	response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return result, nil
	}
	if response.StatusCode != http.StatusOK || response.ContentLength <= 0 || response.ContentLength > maxPortableArchiveBytes {
		return Result{}, errors.New("не удалось проверить размер переносимого архива GitHub")
	}
	result.Package = &Package{Name: name, URL: address, SHA256: digest, Size: response.ContentLength}
	return result, nil
}

func publishedReleaseText(ctx context.Context, client *http.Client, address string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", publishedAssetError(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub вернул HTTP %d при чтении данных стабильного выпуска", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxReply+1))
	if err != nil || len(body) > maxReply {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("не удалось прочитать данные стабильного выпуска GitHub")
	}
	return string(body), nil
}

func publishedAssetError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errDownloadRedirect) {
		return errDownloadRedirect
	}
	// Ошибка транспорта может содержать подписанный адрес CDN.
	return errors.New("не удалось получить данные стабильного выпуска GitHub")
}

func releaseAssetDigest(checksums, name string) (string, error) {
	var digest string
	for _, line := range strings.Split(checksums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || !digestPattern.MatchString("sha256:"+fields[0]) {
			return "", errors.New("некорректный список контрольных сумм GitHub")
		}
		if strings.TrimPrefix(fields[1], "*") == name {
			if digest != "" {
				return "", errors.New("архив повторяется в списке контрольных сумм GitHub")
			}
			digest = fields[0]
		}
	}
	return digest, nil
}

func notesForVersion(changelog, version string) string {
	var lines []string
	found := false
	for _, line := range strings.Split(changelog, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "## ") {
			if found {
				break
			}
			found = line == "## "+version
		} else if found {
			lines = append(lines, line)
		}
	}
	return cleanReleaseNotes(strings.Join(lines, "\n"))
}
