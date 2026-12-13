package reader

import (
	"context"
	"errors"
	"io"
	"os"

	"libreshelf/format"
)

// OpenLocalAudio читает неизменяемый файл из закрытого хранилища устройства без второй копии.
func (m *Manager) OpenLocalAudio(ctx context.Context, path, formatID string) (*Session, error) {
	if !format.IsAudio(formatID) {
		return nil, errors.New("ожидается файл аудиокниги")
	}
	select {
	case m.openSlots <- struct{}{}:
		defer func() { <-m.openSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	handler, err := m.registry.ForFormat(formatID)
	if err != nil {
		return nil, err
	}
	file, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !file.Mode().IsRegular() || file.Size() <= 0 {
		return nil, errors.New("ожидается обычный файл аудиокниги")
	}
	document, err := handler.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	current, err := os.Lstat(path)
	if err != nil || !sameLocalAudio(file, current) {
		return nil, errors.New("файл аудиокниги изменился во время открытия")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.newSessionLocked(Session{Document: document, Path: path, Handler: handler, fileBytes: file.Size(), localAudioFile: file}), nil
}

func sameLocalAudio(original, current os.FileInfo) bool {
	return current.Mode().IsRegular() && original.Size() == current.Size() &&
		original.ModTime().Equal(current.ModTime()) && os.SameFile(original, current)
}

// WithAudioTrack держит исходный файл открытым до завершения ответа.
func (m *Manager) WithAudioTrack(ctx context.Context, id string, index int, send func(string, *io.SectionReader)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	session, err := m.Get(id)
	if err != nil {
		return err
	}
	if session.localAudioFile == nil {
		opened, prepared, err := m.sessionFile(ctx, id)
		if err != nil {
			return err
		}
		defer prepared.Close()
		session = opened
	}
	audio := session.Document.Audio
	if audio == nil || index < 0 || index >= len(audio.Tracks) {
		return errors.New("аудиодорожка отсутствует")
	}
	track := audio.Tracks[index]
	if track.Offset < 0 || track.Size <= 0 || track.Offset > session.fileBytes || track.Size > session.fileBytes-track.Offset {
		return errors.New("байтовый диапазон аудиодорожки повреждён")
	}
	file, err := os.Open(session.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	if session.localAudioFile != nil {
		current, err := file.Stat()
		if err != nil || !sameLocalAudio(session.localAudioFile, current) {
			return errors.New("файл аудиокниги изменился; откройте её повторно")
		}
	}
	send(track.MIME, io.NewSectionReader(file, track.Offset, track.Size))
	return nil
}
