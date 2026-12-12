package epub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"slices"

	"libreshelf/format"
	"libreshelf/format/internal/content"
)

// ImportEditionFingerprint сверяет все записи EPUB, допуская перестановку авторов OPF.
func (h *Handler) ImportEditionFingerprint(ctx context.Context, input io.Reader, expandedLimit int64) (signature [sha256.Size]byte, expanded int64, err error) {
	expandedLimit = min(expandedLimit, h.options.MaxFileBytes)
	if expandedLimit <= 0 {
		return signature, 0, format.ErrLimit
	}
	raw, err := content.ReadAll(ctx, input, h.options.MaxFileBytes)
	if err != nil {
		return signature, 0, err
	}
	files, err := h.archiveEntries(raw)
	if err != nil {
		return signature, 0, err
	}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return signature, 0, err
		}
		if file.UncompressedSize64 > uint64(expandedLimit-expanded) {
			return signature, 0, format.ErrLimit
		}
		if file.FileInfo().IsDir() {
			if file.UncompressedSize64 != 0 || file.CompressedSize64 != 0 {
				return signature, 0, format.ErrMalformed
			}
		} else if !file.Mode().IsRegular() {
			return signature, 0, format.ErrMalformed
		}
		expanded += int64(file.UncompressedSize64)
	}
	bounded := *h
	bounded.options.MaxFileBytes = expandedLimit
	c, err := bounded.loadContainer(ctx, raw, files)
	if err != nil {
		return signature, expanded, err
	}
	if c.root.Child("spine") == nil {
		return signature, expanded, format.ErrMalformed
	}
	identifier := c.root.Attribute("unique-identifier")
	if identifier == "" || !slices.ContainsFunc(c.root.Child("metadata").Children("identifier"), func(n *content.Node) bool {
		return n.Attribute("id") == identifier && n.Text() != ""
	}) {
		return signature, expanded, fmt.Errorf("%w: у выпуска EPUB нет идентификатора", format.ErrMalformed)
	}
	opf, err := sortedCreatorElements(ctx, c.cache[c.opf])
	if err != nil {
		return signature, expanded, err
	}
	digest := sha256.New()
	write := func(data []byte) {
		var size [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(size[:], uint64(len(data)))
		_, _ = digest.Write(size[:n])
		_, _ = digest.Write(data)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := ctx.Err(); err != nil {
			return signature, expanded, err
		}
		entry := files[name]
		write([]byte(entry.Name))
		if entry.FileInfo().IsDir() {
			write([]byte{1})
			continue
		}
		write([]byte{0})
		data, ok := c.cache[name]
		if !ok {
			data, err = content.ZIPRead(ctx, entry, max(1, int64(entry.UncompressedSize64)))
			if err != nil {
				return signature, expanded, err
			}
		}
		if uint64(len(data)) != entry.UncompressedSize64 {
			return signature, expanded, format.ErrMalformed
		}
		if name == c.opf {
			data = opf
		}
		write(data)
	}
	digest.Sum(signature[:0])
	return signature, expanded, ctx.Err()
}

func sortedCreatorElements(ctx context.Context, data []byte) ([]byte, error) {
	const opf = "http://www.idpf.org/2007/opf"
	packageName := xml.Name{Space: opf, Local: "package"}
	metadataName := xml.Name{Space: opf, Local: "metadata"}
	creatorName := xml.Name{Space: "http://purl.org/dc/elements/1.1/", Local: "creator"}
	decoder := xml.NewDecoder(content.Reader{Context: ctx, Source: bytes.NewReader(data)})
	type span struct{ from, to int }
	var spans []span
	opened, inMetadata, seenMetadata := false, false, false
	depth, creatorStart := 0, -1
	for {
		before := int(decoder.InputOffset())
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch element := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if opened || element.Name != packageName {
					return nil, format.ErrMalformed
				}
				opened = true
			}
			if depth == 1 && element.Name == metadataName {
				if seenMetadata {
					return nil, format.ErrMalformed
				}
				inMetadata, seenMetadata = true, true
			}
			if inMetadata && depth == 2 && element.Name == creatorName {
				creatorStart = before
			}
			depth++
		case xml.EndElement:
			depth--
			if creatorStart >= 0 && depth == 2 {
				spans = append(spans, span{from: creatorStart, to: int(decoder.InputOffset())})
				creatorStart = -1
			}
			if depth == 1 {
				inMetadata = false
			}
		}
	}
	if len(spans) < 2 {
		return nil, format.ErrUnsupported
	}
	creators := make([][]byte, 0, len(spans))
	for _, span := range spans {
		creators = append(creators, data[span.from:span.to])
	}
	slices.SortFunc(creators, bytes.Compare)
	// Сохраняем остальные байты OPF, включая атрибуты и уточнения авторов.
	normalized, cursor := make([]byte, 0, len(data)), 0
	for i, span := range spans {
		normalized = append(normalized, data[cursor:span.from]...)
		normalized = append(normalized, creators[i]...)
		cursor = span.to
	}
	return append(normalized, data[cursor:]...), ctx.Err()
}
