package source

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"unicode"
)

var ErrINPXFolders = errors.New("недопустимый список подпапок INPX")

// Specific INPX folder errors retain ErrINPXFolders as their cause.
var (
	ErrINPXFolderCount     = fmt.Errorf("%w: укажите не более 16 подпапок", ErrINPXFolders)
	ErrINPXFolderPath      = fmt.Errorf("%w: пути должны быть относительными и разделяться знаком /", ErrINPXFolders)
	ErrINPXFolderName      = fmt.Errorf("%w: имя подпапки длиннее 255 байт", ErrINPXFolders)
	ErrINPXFolderDuplicate = fmt.Errorf("%w: подпапки должны различаться", ErrINPXFolders)
)

// ValidateINPXFolders проверяет относительные пути независимо от доступности источника.
func ValidateINPXFolders(folders []string) error {
	if len(folders) > 16 {
		return ErrINPXFolderCount
	}
	seen := make(map[string]bool, len(folders))
	for _, folder := range folders {
		if len(folder) > 4096 || !fs.ValidPath(folder) || folder == "." ||
			strings.ContainsAny(folder, "\\:") || strings.ContainsFunc(folder, unicode.IsControl) {
			return ErrINPXFolderPath
		}
		for part := range strings.SplitSeq(folder, "/") {
			if len(part) > 255 {
				return ErrINPXFolderName
			}
		}
		if seen[folder] {
			return ErrINPXFolderDuplicate
		}
		seen[folder] = true
	}
	return nil
}

// INPXFolderLabels различает одноимённые папки, не раскрывая родительские пути.
func INPXFolderLabels(folders []string) []string {
	labels := make([]string, len(folders))
	used := make(map[string]int, len(folders))
	for i, folder := range folders {
		labels[i] = path.Base(folder)
		used[labels[i]]++
	}
	for i, label := range labels {
		if used[label] < 2 {
			continue
		}
		for suffix := 1; ; suffix++ {
			candidate := label + " (" + strconv.Itoa(suffix) + ")"
			if used[candidate] == 0 {
				labels[i] = candidate
				used[candidate] = 1
				break
			}
		}
	}
	return labels
}
