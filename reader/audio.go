package reader

import (
	"context"
	"errors"
	"io"
	"os"
)

// WithAudioTrack держит байтовый диапазон в кэше до завершения ответа.
func (m *Manager) WithAudioTrack(ctx context.Context, id string, index int, send func(string, *io.SectionReader)) error {
	session, prepared, err := m.sessionFile(ctx, id)
	if err != nil {
		return err
	}
	defer prepared.Close()
	audio := session.Document.Audio
	if audio == nil || index < 0 || index >= len(audio.Tracks) {
		return errors.New("аудиодорожка отсутствует")
	}
	track := audio.Tracks[index]
	if track.Offset < 0 || track.Size <= 0 || track.Offset > session.fileBytes || track.Size > session.fileBytes-track.Offset {
		return errors.New("байтовый диапазон аудиодорожки повреждён")
	}
	file, err := os.Open(prepared.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	send(track.MIME, io.NewSectionReader(file, track.Offset, track.Size))
	return nil
}
