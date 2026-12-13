//go:build linux || darwin

package main

import (
	"errors"
	"syscall"
)

func checkAudioDiskSpace(path string, bytes int64) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Bsize <= 0 {
		return errors.New("не удалось проверить свободное место на устройстве")
	}
	if bytes <= 0 || uint64(bytes-1)/uint64(st.Bsize) >= uint64(st.Bavail) {
		return errors.New("недостаточно свободного места для аудиокниги")
	}
	return nil
}
