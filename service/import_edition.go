package service

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/catalog"
	"libreshelf/format"
	"libreshelf/format/epub"
	"libreshelf/format/fb2"
	"libreshelf/source"
)

func (a *App) findImportedEdition(ctx context.Context, file importFile, handler format.Handler, metadata book.Metadata) (catalog.Record, error) {
	const maxFileBytes, maxReadBytes = 8 << 20, 24 << 20
	formatID := handler.ID()
	if file.size > maxFileBytes || (formatID != "fb2" && formatID != "epub") {
		return catalog.Record{}, nil
	}
	authors := normalizedEditionAuthors(metadata.Authors)
	if len(authors) == 0 || (formatID == "epub" && len(authors) < 2) {
		return catalog.Record{}, nil
	}
	fingerprintEdition := fb2.ImportEditionFingerprint
	remainingExpanded := int64(maxReadBytes)
	if formatID == "epub" {
		reader, ok := handler.(*epub.Handler)
		if !ok {
			return catalog.Record{}, nil
		}
		fingerprintEdition = func(ctx context.Context, input io.Reader) ([32]byte, error) {
			fingerprint, expanded, err := reader.ImportEditionFingerprint(ctx, input, remainingExpanded)
			remainingExpanded -= expanded
			return fingerprint, err
		}
	}
	candidates, err := a.Catalog.EditionCandidates(ctx, formatID, strings.ToLower(metadata.Title), metadata.Language)
	if err != nil {
		return catalog.Record{}, err
	}
	remaining := int64(maxReadBytes) - file.size
	var fingerprint [32]byte
	computed := false
	for _, candidate := range candidates {
		if remainingExpanded <= 0 {
			break
		}
		if formatID == "epub" && slices.Equal(metadata.Authors, candidate.Metadata.Authors) {
			continue
		}
		if !canReadCopy(candidate) || candidate.Size <= 0 || candidate.Size > maxFileBytes || candidate.Size > remaining ||
			!slices.Equal(authors, normalizedEditionAuthors(candidate.Metadata.Authors)) {
			continue
		}
		if !computed {
			input, err := os.Open(file.path)
			if err != nil {
				return catalog.Record{}, err
			}
			fingerprint, err = fingerprintEdition(ctx, source.LimitReadCloser(ctx, input, file.size))
			_ = input.Close()
			if err != nil {
				return catalog.Record{}, ctx.Err()
			}
			computed = true
		}
		other, err := a.Resolver.Open(ctx, candidate.Location)
		if err == nil {
			remaining -= candidate.Size
			value, err := fingerprintEdition(ctx, source.LimitReadCloser(ctx, other, candidate.Size))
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
