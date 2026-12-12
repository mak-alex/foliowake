package fb2

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"libreshelf/format/internal/content"
)

// EditionFingerprint различает версии FB2, включая разметку, примечания и иллюстрации внутри книги.
func EditionFingerprint(ctx context.Context, input io.Reader) ([sha256.Size]byte, error) {
	return editionFingerprint(ctx, input, false)
}

// ImportEditionFingerprint учитывает сведения об издании и не зависит от порядка соавторов.
func ImportEditionFingerprint(ctx context.Context, input io.Reader) ([sha256.Size]byte, error) {
	return editionFingerprint(ctx, input, true)
}

func editionFingerprint(ctx context.Context, input io.Reader, forImport bool) ([sha256.Size]byte, error) {
	var result [sha256.Size]byte
	root, err := content.XMLReader(ctx, input, false)
	if err != nil {
		return result, err
	}
	bodies := root.Children("body")
	description := root.Child("description")
	info := description.Child("document-info")
	id, version := info.Child("id").Text(), info.Child("version").Text()
	if root.Name != "FictionBook" || len(bodies) == 0 || id == "" || version == "" {
		return result, errors.New("издание FB2 не имеет идентификатора, версии или текста")
	}
	hash := sha256.New()
	write := func(value string) {
		var length [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(length[:], uint64(len(value)))
		_, _ = hash.Write(length[:n])
		_, _ = io.WriteString(hash, value)
	}
	write(id)
	write(version)
	images := map[string]bool{}
	var walk func(*content.Node) error
	walk = func(n *content.Node) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		write("node")
		write(n.Name)
		attrs := make([]string, 0, len(n.Attr))
		for _, attribute := range n.Attr {
			if attribute.Name.Space == "xmlns" || attribute.Name.Local == "xmlns" {
				continue
			}
			attrs = append(attrs, attribute.Name.Space+"\x00"+attribute.Name.Local+"\x00"+attribute.Value)
		}
		slices.Sort(attrs)
		for _, attribute := range attrs {
			write("attribute")
			write(attribute)
		}
		if n.Name == "image" {
			if ref, ok := strings.CutPrefix(n.Attribute("href"), "#"); ok && ref != "" {
				images[ref] = true
			}
		}
		var run strings.Builder
		flush := func() {
			text := run.String()
			words := strings.Join(strings.Fields(text), " ")
			if words != "" {
				write("text")
				if forImport {
					words = text
				} else {
					first, _ := utf8.DecodeRuneInString(text)
					last, _ := utf8.DecodeLastRuneInString(text)
					if unicode.IsSpace(first) {
						words = " " + words
					}
					if unicode.IsSpace(last) {
						words += " "
					}
				}
				write(words)
			} else if text != "" {
				switch n.Name {
				case "p", "v", "a", "emphasis", "strong", "code", "strikethrough", "sub", "sup", "td", "th", "text-author", "subtitle":
					write("text")
					if forImport {
						write(text)
					} else {
						write(" ")
					}
				}
			}
			run.Reset()
		}
		for _, part := range n.Parts {
			if part.Node == nil {
				run.WriteString(part.Text)
				continue
			}
			flush()
			if err := walk(part.Node); err != nil {
				return err
			}
		}
		flush()
		write("end")
		return nil
	}
	if forImport {
		if title := description.Child("title-info"); title != nil {
			authors := title.Children("author")
			slices.SortStableFunc(authors, func(a, b *content.Node) int { return strings.Compare(a.Text(), b.Text()) })
			for i, part := range title.Parts {
				if part.Node != nil && part.Node.Name == "author" {
					title.Parts[i].Node, authors = authors[0], authors[1:]
				}
			}
		}
		if err := walk(description); err != nil {
			return result, err
		}
		for _, style := range root.Children("stylesheet") {
			if err := walk(style); err != nil {
				return result, err
			}
		}
	}
	for _, body := range bodies {
		if err := walk(body); err != nil {
			return result, err
		}
	}
	resources := map[string]*content.Node{}
	for _, resource := range root.Children("binary") {
		id := resource.Attribute("id")
		if images[id] {
			if resources[id] != nil {
				return result, errors.New("повторяющийся идентификатор иллюстрации FB2")
			}
			resources[id] = resource
		}
	}
	refs := make([]string, 0, len(images))
	for id := range images {
		refs = append(refs, id)
	}
	slices.Sort(refs)
	for _, id := range refs {
		resource := resources[id]
		if resource == nil {
			return result, errors.New("не найдена иллюстрация FB2")
		}
		decoded := base64.NewDecoder(base64.StdEncoding, strings.NewReader(strings.Join(strings.Fields(resource.Text()), "")))
		picture := sha256.New()
		if _, err := io.Copy(picture, content.Reader{Context: ctx, Source: decoded}); err != nil {
			return result, err
		}
		write(id)
		write(resource.Attribute("content-type"))
		write(string(picture.Sum(nil)))
	}
	hash.Sum(result[:0])
	return result, ctx.Err()
}
