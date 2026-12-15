package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"

	"libreshelf/catalog"
	"libreshelf/source"
)

// BookCopies хранит результаты побайтной сверки отдельно от совпадений метаданных.
type BookCopies struct {
	Items              []catalog.Record `json:"items"`
	Possible           []catalog.Record `json:"possible,omitempty"`
	Hidden             []string         `json:"hidden,omitempty"`
	Incomplete         bool             `json:"incomplete"`
	PossibleIncomplete bool             `json:"possible_incomplete,omitempty"`
}

// BookCopies сверяет исходные байты ограниченного числа локальных экземпляров по запросу пользователя.
func (a *App) BookCopies(ctx context.Context, id string) (BookCopies, error) {
	out := BookCopies{Items: []catalog.Record{}}
	original, err := a.Catalog.Get(ctx, id)
	if err != nil {
		return out, err
	}
	if !canReadCopy(original) {
		return out, errors.New("для проверки копий требуется доступный локальный файл")
	}
	candidates, truncated, err := a.Catalog.CopyCandidates(ctx, id)
	if err != nil {
		return out, err
	}
	out.Incomplete = truncated
	if len(candidates) > 0 {
		digest, err := a.copyDigest(ctx, original.Location)
		if err != nil {
			return out, fmt.Errorf("не удалось прочитать исходный файл: %w", err)
		}
		for _, candidate := range candidates {
			if !canReadCopy(candidate) {
				out.Incomplete = true
				continue
			}
			other, err := a.copyDigest(ctx, candidate.Location)
			if err != nil {
				if ctx.Err() != nil {
					return out, ctx.Err()
				}
				out.Incomplete = true
				continue
			}
			if other == digest {
				out.Items = append(out.Items, candidate)
			}
		}
	}
	if authors := normalizedEditionAuthors(original.Metadata.Authors); len(authors) != 0 {
		possible, truncated, err := a.Catalog.MetadataCopyCandidates(ctx, id)
		if err != nil {
			return out, err
		}
		out.PossibleIncomplete = truncated
		for _, candidate := range possible {
			if !canReadCopy(candidate) || !slices.Equal(authors, normalizedEditionAuthors(candidate.Metadata.Authors)) ||
				slices.ContainsFunc(out.Items, func(exact catalog.Record) bool { return exact.ID == candidate.ID }) {
				continue
			}
			if len(out.Possible) == 12 {
				out.PossibleIncomplete = true
				break
			}
			out.Possible = append(out.Possible, candidate)
		}
	}
	for _, candidate := range slices.Concat(out.Items, out.Possible) {
		hidden, err := a.Catalog.CopyHidden(ctx, candidate.ID)
		if err != nil {
			return out, err
		}
		if hidden {
			out.Hidden = append(out.Hidden, candidate.ID)
		}
	}
	return out, ctx.Err()
}

func canReadCopy(record catalog.Record) bool {
	return record.Location.URL == "" && (record.Location.Path != "" || record.Location.Archive != "") &&
		(record.Availability == "present" || record.Availability == "unknown")
}

func (a *App) copyDigest(ctx context.Context, location source.Locator) ([sha256.Size]byte, error) {
	return a.boundedCopyDigest(ctx, location, 0)
}

// MatchesDownloadedComic сверяет текущий локальный исходник в пределах размера загрузки Android.
func (a *App) MatchesDownloadedComic(ctx context.Context, record catalog.Record, expected [sha256.Size]byte) bool {
	if (record.Format != "cbr" && record.Format != "cbz") || !canReadCopy(record) || record.Size <= 0 || record.Size > 128<<20 {
		return false
	}
	actual, err := a.boundedCopyDigest(ctx, record.Location, record.Size)
	return err == nil && actual == expected
}

func (a *App) boundedCopyDigest(ctx context.Context, location source.Locator, expectedSize int64) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	input, err := a.Resolver.Open(ctx, location)
	if err != nil {
		return digest, err
	}
	defer input.Close()
	var body io.Reader = input
	if expectedSize > 0 {
		body = io.LimitReader(body, expectedSize+1)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, body)
	if err != nil {
		return digest, err
	}
	if expectedSize > 0 && n != expectedSize {
		return digest, errors.New("размер исходного файла изменился")
	}
	hash.Sum(digest[:0])
	return digest, ctx.Err()
}
