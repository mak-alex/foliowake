package fb2

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"strings"
	"unicode"
)

// ReadMetadata извлекает описание и проверенную обложку из раскрытого потока FB2.
func (h *Handler) ReadMetadata(ctx context.Context, input io.Reader) (*book.Document, error) {
	raw, err := content.ReadAll(ctx, input, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	return h.readMetadata(ctx, raw)
}

// InspectWithCover извлекает описание и заявленную обложку без построения глав.
func (h *Handler) InspectWithCover(ctx context.Context, name string, maxCoverBytes int64) (book.Metadata, book.Resource, error) {
	if maxCoverBytes <= 0 {
		metadata, err := h.Inspect(ctx, name)
		return metadata, book.Resource{}, err
	}
	raw, err := h.read(ctx, name)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	coverHandler := *h
	coverHandler.options.MaxResourceBytes = min(h.options.MaxResourceBytes, maxCoverBytes)
	doc, err := coverHandler.readMetadata(ctx, raw)
	if err != nil {
		if ctx.Err() != nil {
			return book.Metadata{}, book.Resource{}, ctx.Err()
		}
		metadata, err := h.Inspect(ctx, name)
		return metadata, book.Resource{}, err
	}
	if doc.Metadata.Title == "" {
		doc.Metadata.Title = content.FileTitle(name)
	}
	return doc.Metadata, doc.Resources[doc.Metadata.CoverID], nil
}

func (h *Handler) readMetadata(ctx context.Context, raw []byte) (*book.Document, error) {
	var body, earlyBinary bool
	root, err := content.XMLChildren(ctx, bytes.NewReader(raw), func(root *content.Node, child xml.StartElement) bool {
		switch child.Name.Local {
		case "body":
			body = true
		case "description":
			return root.Child("description") == nil
		case "binary":
			if root.Child("description") == nil {
				earlyBinary = true
				return false
			}
			return isCoverBinary(child, coverReference(root))
		}
		return false
	})
	if err != nil {
		return nil, err
	}
	if root.Name != "FictionBook" {
		return nil, fmt.Errorf("%w: ожидается FictionBook", format.ErrMalformed)
	}
	if !body {
		return nil, fmt.Errorf("%w: отсутствует тело FB2", format.ErrMalformed)
	}
	doc := &book.Document{Metadata: metadata(root, ""), Format: h.ID(), Capabilities: h.Capabilities()}
	ref := coverReference(root)
	if ref == "" {
		return doc, ctx.Err()
	}
	if earlyBinary {
		// Некоторые книги помещают бинарные ресурсы перед описанием публикации.
		root, err = content.XMLChildren(ctx, bytes.NewReader(raw), func(_ *content.Node, child xml.StartElement) bool {
			return isCoverBinary(child, ref)
		})
		if err != nil {
			return nil, err
		}
	}
	resources := content.NewResourceSet(h.options)
	for _, binary := range root.Children("binary") {
		id, err := h.addImage(ctx, resources, binary)
		if err == nil {
			doc.Metadata.CoverID = id
			doc.Resources = resources.Values
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(doc.Warnings) < 100 {
			doc.Warnings = append(doc.Warnings, "Ресурс "+ref+" "+err.Error())
		}
	}
	return doc, ctx.Err()
}

func isCoverBinary(child xml.StartElement, ref string) bool {
	n := content.Node{Attr: child.Attr}
	return ref != "" && child.Name.Local == "binary" && n.Attribute("id") == ref
}

func coverReference(root *content.Node) string {
	if image := root.Child("description").Child("title-info").Child("coverpage").Child("image"); image != nil {
		return strings.TrimPrefix(image.Attribute("href"), "#")
	}
	return ""
}

func (h *Handler) addImage(ctx context.Context, resources *content.ResourceSet, binary *content.Node) (string, error) {
	encoded := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, binary.Text())
	data, err := content.ReadAll(ctx, base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), h.options.MaxResourceBytes)
	if err != nil {
		return "", fmt.Errorf("не прочитан: %w", err)
	}
	id, err := resources.AddImage(data)
	if err != nil {
		return "", fmt.Errorf("пропущен: %w", err)
	}
	return id, nil
}
