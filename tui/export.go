package tui

import (
	"context"
	"errors"
	"io"
	"libreshelf/catalog"
	"libreshelf/service"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

var (
	errExportNotRegular = errors.New("назначение должно быть обычным файлом; ссылки и каталоги не заменяются")
	errExportOriginal   = errors.New("файл назначения совпадает с оригиналом книги или архивом")
	errExportPrepared   = errors.New("файл назначения совпадает с подготовленным документом")
	errExportChanged    = errors.New("назначение изменилось во время экспорта; повторите действие")
	errExportMissing    = errors.New("файл назначения исчез после подтверждения; повторите экспорт")
)

type exportExists struct {
	path string
	info os.FileInfo
}

func (e *exportExists) Error() string {
	return "файл назначения уже существует: " + e.path
}

func (m *model) exportBookForm(id string, record catalog.Record) {
	filename := record.Location.Member
	if filename == "" {
		filename = record.Location.Path
	}
	if filename != "" {
		filename = filepath.Base(filename)
	} else {
		filename = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
				return '_'
			}
			return r
		}, record.Metadata.Title)
		name := []rune(strings.Trim(filename, " ."))
		if len(name) > 120 {
			name = name[:120]
		}
		filename = string(name)
		if filename == "" {
			filename = "book"
		}
		if record.Format != "" {
			filename += "." + record.Format
		}
	}
	destination := filepath.Join(m.app.DataDir, "exports", filename)
	m.openForm(m.tr("Экспорт исходной книги", "Export the original book", "Кітаптың түпнұсқасын экспорттау"), []field{textField("path", m.tr("Файл назначения", "Destination file", "Мақсатты файл"), destination, m.tr("Сохраняются исходные байты книги; формат не преобразуется", "The original book bytes are saved without converting the format", "Кітаптың түпнұсқа байттары сақталады; пішім өзгермейді"))}, func(values map[string]string) error {
		path := strings.TrimSpace(values["path"])
		if path == "" {
			return errors.New(m.tr("укажите файл назначения", "enter the destination file", "мақсатты файлды көрсетіңіз"))
		}
		m.startBookExport(id, path, nil, m.dialog)
		return nil
	})
}

func (m *model) startBookExport(id, path string, expected os.FileInfo, form *dialog) {
	m.mutate(func(ctx context.Context) (any, error) { return exportOriginal(ctx, m.app, id, path, expected) }, func(m *model, value any, err error) {
		var exists *exportExists
		if errors.As(err, &exists) {
			m.dialog = form
			m.confirm(m.tr("Заменить существующий файл?", "Replace the existing file?", "Бар файлды ауыстыру керек пе?"), m.formatNumbers(m.tr("%s\nРазмер: %d байт. Этот файл будет заменён исходными байтами выбранной книги.", "%s\nSize: %d bytes. This file will be replaced with the original bytes of the selected book.", "%s\nӨлшемі: %d байт. Бұл файл таңдалған кітаптың түпнұсқа байттарымен ауыстырылады."), exists.path, exists.info.Size()), func() {
				m.dialog = form
				m.startBookExport(id, exists.path, exists.info, form)
			})
			return
		}
		if err != nil {
			m.failure(err)
			return
		}
		if m.dialog == form {
			m.dialog = nil
		}
		m.toast(m.formatNumbers(m.tr("Книга экспортирована: %d байт · %s", "Book exported: %d bytes · %s", "Кітап экспортталды: %d байт · %s"), value.(int64), path), false)
	})
}

func sameExportVersion(first, second os.FileInfo) bool {
	return first != nil && second != nil && os.SameFile(first, second) && first.Size() == second.Size() && first.ModTime().Equal(second.ModTime())
}

func exportTarget(path string, expected os.FileInfo) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errExportNotRegular
	}
	if !sameExportVersion(expected, info) {
		return nil, &exportExists{path: path, info: info}
	}
	return info, nil
}

// exportOriginal копирует файл потоком; подтверждение относится к наблюдавшейся версии назначения.
func exportOriginal(ctx context.Context, app *service.App, id, destination string, expected os.FileInfo) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	path, err := filepath.Abs(destination)
	if err != nil {
		return 0, err
	}
	record, err := app.Catalog.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	// Сравнение с оригиналом выполняется до предложения перезаписи.
	if target, statErr := os.Stat(path); statErr == nil {
		for _, original := range []string{record.Location.Path, record.Location.Archive} {
			if original == "" {
				continue
			}
			if input, err := os.Stat(original); err == nil && os.SameFile(input, target) {
				return 0, errExportOriginal
			}
		}
	}
	target, err := exportTarget(path, expected)
	if err != nil {
		return 0, err
	}
	prepared, err := app.Reader.Acquire(ctx, record.Location, record.Format)
	if err != nil {
		return 0, err
	}
	defer prepared.Close()
	input, err := os.Open(prepared.Path)
	if err != nil {
		return 0, err
	}
	defer input.Close()
	if inputInfo, err := input.Stat(); err != nil {
		return 0, err
	} else if target != nil && os.SameFile(inputInfo, target) {
		return 0, errExportPrepared
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return 0, err
	}
	var output *os.File
	if target == nil {
		output, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			_, checkErr := exportTarget(path, nil)
			if checkErr == nil {
				checkErr = errExportChanged
			}
			return 0, checkErr
		}
	} else {
		output, err = os.CreateTemp(filepath.Dir(path), ".libreshelf-export-*")
	}
	if err != nil {
		return 0, err
	}
	name := output.Name()
	committed := false
	defer func() {
		output.Close()
		if !committed {
			_ = os.Remove(name)
		}
	}()
	count, err := io.CopyBuffer(output, exportReader{ctx: ctx, reader: input}, make([]byte, 64<<10))
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = output.Sync()
	}
	closeErr := output.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return count, err
	}
	if err := ctx.Err(); err != nil {
		return count, err
	}
	if target != nil {
		current, err := exportTarget(path, expected)
		if err != nil {
			return count, err
		}
		if current == nil {
			return count, errExportMissing
		}
		if err := os.Rename(name, path); err != nil {
			return count, err
		}
	}
	committed = true
	return count, nil
}

type exportReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r exportReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
