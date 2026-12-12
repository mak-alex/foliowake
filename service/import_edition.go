package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/epub"
	"libreshelf/format/fb2"
	"libreshelf/source"
)

const EPUBCreatorOrderEquivalence = "epub-creator-order-v1"

// AnchorEquivalence указывает, между какими оригиналами действительна эквивалентность позиций.
type AnchorEquivalence struct {
	Kind              string `json:"kind"`
	UploadedContentID string `json:"uploaded_content_id"`
	RetainedContentID string `json:"retained_content_id"`
}

type editionImportMode uint8

const (
	localEditionImport editionImportMode = iota
	exactEPUBImport
	equivalentEPUBImport
)

func (a *App) findImportedEdition(ctx context.Context, file importFile, handler format.Handler, metadata book.Metadata, mode editionImportMode) (ImportedBook, error) {
	const maxFileBytes, maxReadBytes = 8 << 20, 24 << 20
	formatID := handler.ID()
	if file.size > maxFileBytes || (formatID != "fb2" && formatID != "epub") {
		return ImportedBook{}, nil
	}
	authors := normalizedEditionAuthors(metadata.Authors)
	if len(authors) == 0 || (formatID == "epub" && (len(authors) < 2 || mode == exactEPUBImport)) {
		return ImportedBook{}, nil
	}
	fingerprintEdition := func(ctx context.Context, input io.Reader) (fingerprint, raw [sha256.Size]byte, err error) {
		fingerprint, err = fb2.ImportEditionFingerprint(ctx, input)
		return fingerprint, raw, err
	}
	remainingExpanded := int64(maxReadBytes)
	if formatID == "epub" {
		reader, ok := handler.(*epub.Handler)
		if !ok {
			return ImportedBook{}, nil
		}
		fingerprintEdition = func(ctx context.Context, input io.Reader) (fingerprint, raw [sha256.Size]byte, err error) {
			hash := sha256.New()
			fingerprint, expanded, err := reader.ImportEditionFingerprint(ctx, io.TeeReader(input, hash), remainingExpanded)
			remainingExpanded -= expanded
			hash.Sum(raw[:0])
			return fingerprint, raw, err
		}
	}
	candidates, err := a.Catalog.EditionCandidates(ctx, formatID, strings.ToLower(metadata.Title), metadata.Language)
	if err != nil {
		return ImportedBook{}, err
	}
	remaining := int64(maxReadBytes) - file.size
	var fingerprint [32]byte
	computed := false
	for _, candidate := range candidates {
		if remainingExpanded <= 0 {
			break
		}
		if !canReadCopy(candidate) || candidate.Size <= 0 || candidate.Size > maxFileBytes || candidate.Size > remaining ||
			!slices.Equal(authors, normalizedEditionAuthors(candidate.Metadata.Authors)) {
			continue
		}
		if !computed {
			input, err := os.Open(file.path)
			if err != nil {
				return ImportedBook{}, err
			}
			var raw [sha256.Size]byte
			fingerprint, raw, err = fingerprintEdition(ctx, source.LimitReadCloser(ctx, input, file.size))
			_ = input.Close()
			if err != nil {
				return ImportedBook{}, ctx.Err()
			}
			if formatID == "epub" && raw != file.digest {
				return ImportedBook{}, errors.New("EPUB изменился во время проверки издания")
			}
			computed = true
		}
		other, err := a.Resolver.Open(ctx, candidate.Location)
		if err == nil {
			remaining -= candidate.Size
			value, retained, err := fingerprintEdition(ctx, source.LimitReadCloser(ctx, other, candidate.Size))
			_ = other.Close()
			if err == nil && value == fingerprint {
				match := ImportedBook{Record: candidate, Duplicate: true}
				if formatID == "epub" && mode == equivalentEPUBImport && retained != file.digest {
					match.AnchorEquivalence = &AnchorEquivalence{
						Kind: EPUBCreatorOrderEquivalence, UploadedContentID: "sha256:" + hex.EncodeToString(file.digest[:]),
						RetainedContentID: "sha256:" + hex.EncodeToString(retained[:]),
					}
				}
				return match, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return ImportedBook{}, err
		}
	}
	return ImportedBook{}, ctx.Err()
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
