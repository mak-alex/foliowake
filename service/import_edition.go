package service

import (
	"context"
	"os"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format/fb2"
	"libreshelf/source"
)

func (a *App) findImportedFB2Edition(ctx context.Context, file importFile, metadata book.Metadata) (catalog.Record, error) {
	const maxFileBytes, maxReadBytes = 8 << 20, 24 << 20
	authors := normalizedEditionAuthors(metadata.Authors)
	if len(authors) == 0 || file.size > maxFileBytes {
		return catalog.Record{}, nil
	}
	candidates, err := a.Catalog.FB2EditionCandidates(ctx, strings.ToLower(metadata.Title), metadata.Language)
	if err != nil {
		return catalog.Record{}, err
	}
	remaining := int64(maxReadBytes) - file.size
	var fingerprint [32]byte
	computed := false
	for _, candidate := range candidates {
		if !canReadCopy(candidate) || candidate.Size <= 0 || candidate.Size > maxFileBytes || candidate.Size > remaining ||
			!slices.Equal(authors, normalizedEditionAuthors(candidate.Metadata.Authors)) {
			continue
		}
		if !computed {
			input, err := os.Open(file.path)
			if err != nil {
				return catalog.Record{}, err
			}
			fingerprint, err = fb2.ImportEditionFingerprint(ctx, source.LimitReadCloser(ctx, input, file.size))
			_ = input.Close()
			if err != nil {
				return catalog.Record{}, ctx.Err()
			}
			computed = true
		}
		other, err := a.Resolver.Open(ctx, candidate.Location)
		if err == nil {
			remaining -= candidate.Size
			value, err := fb2.ImportEditionFingerprint(ctx, source.LimitReadCloser(ctx, other, candidate.Size))
			_ = other.Close()
			if err == nil && value == fingerprint {
				return candidate, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return catalog.Record{}, err
		}
	}
	return catalog.Record{}, ctx.Err()
}

func normalizedEditionAuthors(authors []string) []string {
	names := make([]string, 0, len(authors))
	for _, author := range authors {
		if name := strings.ToLower(strings.Join(strings.Fields(author), " ")); name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
