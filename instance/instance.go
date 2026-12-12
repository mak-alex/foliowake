// Package instance обеспечивает единственного владельца локального каталога данных.
package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ErrInUse означает, что каталог уже принадлежит другому экземпляру приложения.
var ErrInUse = errors.New("каталог данных уже используется другим экземпляром LibreShelf")

const lockName = "instance.lock"

// Lock удерживает системную блокировку до Close или завершения процесса.
// Значение нельзя копировать после первого использования.
type Lock struct {
	file     *os.File
	once     sync.Once
	closeErr error
}

// Acquire немедленно получает исключительное владение каталогом либо возвращает ошибку.
// Отсутствующий каталог создаётся с правами пользователя; существующий файл блокировки
// сохраняется, поскольку удаление файла нарушило бы взаимное исключение через его inode.
func Acquire(dir string) (*Lock, error) {
	if dir == "" {
		return nil, errors.New("каталог данных не указан")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("путь каталога данных: %w", err)
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return nil, fmt.Errorf("создание каталога данных: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(absolute, lockName), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("открытие блокировки каталога: %w", err)
	}
	return acquire(file, absolute)
}

// AcquireExisting удерживает блокировку существующего профиля без создания файлов.
func AcquireExisting(root *os.Root) (*Lock, error) {
	info, err := root.Lstat(lockName)
	if err != nil {
		return nil, fmt.Errorf("проверка блокировки каталога: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("блокировка профиля должна быть обычным файлом")
	}
	file, err := root.OpenFile(lockName, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("открытие блокировки каталога: %w", err)
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if !os.SameFile(info, opened) {
		return nil, errors.Join(errors.New("файл блокировки профиля изменился"), file.Close())
	}
	return acquire(file, root.Name())
}

func acquire(file *os.File, directory string) (*Lock, error) {
	if err := acquireFile(file); err != nil {
		_ = file.Close()
		if errors.Is(err, ErrInUse) {
			return nil, fmt.Errorf("%w: %s", ErrInUse, directory)
		}
		return nil, fmt.Errorf("блокировка каталога %s: %w", directory, err)
	}
	return &Lock{file: file}, nil
}

// Close освобождает владение ровно один раз и не удаляет файл блокировки.
func (lock *Lock) Close() error {
	if lock == nil {
		return nil
	}
	lock.once.Do(func() {
		if lock.file != nil {
			lock.closeErr = errors.Join(releaseFile(lock.file), lock.file.Close())
		}
	})
	return lock.closeErr
}
