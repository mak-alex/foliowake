package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"libreshelf/catalog"
	"libreshelf/source"
)

// BookCopies перечисляет подтверждённые побайтные копии и отмечает неполную проверку кандидатов.
type BookCopies struct {
	Items      []catalog.Record `json:"items"`
	Incomplete bool             `json:"incomplete"`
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
	if len(candidates) == 0 {
		return out, nil
	}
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
	return out, ctx.Err()
}

func canReadCopy(record catalog.Record) bool {
	return record.Location.URL == "" && (record.Location.Path != "" || record.Location.Archive != "") &&
		(record.Availability == "present" || record.Availability == "unknown")
}

func (a *App) copyDigest(ctx context.Context, location source.Locator) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	input, err := a.Resolver.Open(ctx, location)
	if err != nil {
		return digest, err
	}
	defer input.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, input); err != nil {
		return digest, err
	}
	hash.Sum(digest[:0])
	return digest, ctx.Err()
}
