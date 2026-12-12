package format

import (
	"archive/zip"
	"context"
	"errors"

	"libreshelf/source"
)

// SelectOPDSArchiveMember выбирает единственную публикацию в ZIP. Контейнеры EPUB, CBR и CBZ возвращаются целиком.
func (r *Registry) SelectOPDSArchiveMember(ctx context.Context, archive *zip.Reader, hint Handler, maxEntries int, maxBytes int64) (*zip.File, Handler, error) {
	if len(archive.File) > maxEntries {
		return nil, nil, source.ErrLimitExceeded
	}
	var member *zip.File
	var detected Handler
	for _, entry := range archive.File {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if entry.Name == "META-INF/container.xml" && (hint == nil || hint.ID() == "epub") {
			epub, err := r.ForFormat("epub")
			return nil, epub, err
		}
		if !entry.Mode().IsRegular() || source.IsAppleDouble(entry.Name) {
			continue
		}
		candidate, err := r.ForPath(entry.Name)
		if err != nil || hint != nil && candidate.ID() != hint.ID() {
			continue
		}
		if member != nil {
			return nil, nil, errors.New("загрузка OPDS содержит несколько книг; выберите одну публикацию")
		}
		member, detected = entry, candidate
	}
	if member == nil && hint != nil && IsComic(hint.ID()) {
		return nil, hint, nil
	}
	if member == nil {
		return nil, nil, errors.New("публикация отсутствует внутри загруженного ZIP")
	}
	if _, err := source.SafeMember(member.Name); err != nil {
		return nil, nil, err
	}
	if member.UncompressedSize64 > uint64(maxBytes) {
		return nil, nil, source.ErrLimitExceeded
	}
	return member, detected, nil
}
