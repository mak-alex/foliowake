//go:build !linux && !darwin

package main

import "errors"

func checkAudioDiskSpace(string, int64) error {
	return errors.New("не удалось проверить свободное место на устройстве")
}
