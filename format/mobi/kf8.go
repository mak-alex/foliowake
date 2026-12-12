package mobi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
)

type kf8Header struct{ flow, toc, fragment, skeleton uint32 }

type kf8Span struct{ chapter, offset, length int }

const maxKF8Entries = 100000

func (p *publication) kf8Chapters(ctx context.Context, doc *book.Document, raw []byte, options format.Options, imageAt func(int64) string) error {
	if p.kf8.flow != noIndex {
		if p.kf8.flow <= uint32(p.recordCount) || p.kf8.flow >= uint32(len(p.offsets)-1-p.start) {
			return kf8Invalid
		}
		fdst, err := p.record(ctx, p.start+int(p.kf8.flow), 1<<20)
		if err != nil {
			return err
		}
		if len(fdst) < 20 || string(fdst[:4]) != "FDST" || binary.BigEndian.Uint32(fdst[8:]) == 0 {
			return kf8Invalid
		}
		start, end := binary.BigEndian.Uint32(fdst[12:]), binary.BigEndian.Uint32(fdst[16:])
		if start != 0 || end == 0 || uint64(end) > uint64(len(raw)) {
			return kf8Invalid
		}
		raw = raw[:end]
	}
	skeletons, _, err := p.index(ctx, p.kf8.skeleton, min(options.MaxChapters, maxKF8Entries), "\x01\x06", false)
	if err != nil {
		return err
	}
	fragments, _, err := p.index(ctx, p.kf8.fragment, min(options.MaxArchiveEntries, maxKF8Entries), "\x04\x06", false)
	if err != nil {
		return err
	}
	sections, positions, err := assembleKF8(ctx, raw, skeletons, fragments, options.MaxFileBytes)
	if err != nil {
		return err
	}
	anchors := make([]map[int]bool, len(sections))
	numAnchors := 0
	addAnchor := func(chapter, at int) string {
		if at < 0 || at >= len(sections[chapter]) {
			return ""
		}
		if anchors[chapter] == nil {
			anchors[chapter] = make(map[int]bool)
		}
		if !anchors[chapter][at] {
			numAnchors++
			anchors[chapter][at] = true
		}
		return kf8Anchor(at)
	}
	addTarget := func(fragment, offset int) string {
		position, ok := positions[fragment]
		if !ok || offset < 0 || offset > position.length {
			return ""
		}
		return addAnchor(position.chapter, position.offset+offset)
	}
	titles := make(map[int]string)
	if p.kf8.toc != noIndex {
		items, labels, err := p.index(ctx, p.kf8.toc, min(options.MaxArchiveEntries, maxKF8Entries), "\x01\x03\x04\x06", true)
		if err != nil {
			return err
		}
		for _, item := range items {
			name, address, level := item.tags[3], item.tags[6], item.tags[4]
			if len(name) == 0 || labels[name[0]] == "" {
				continue
			}
			chapter, anchor := -1, ""
			chapterStart := false
			if len(address) == 2 {
				chapter = positions[address[0]].chapter
				anchor = addTarget(address[0], address[1])
			}
			if offset := item.tags[1]; anchor == "" && len(offset) != 0 {
				chapter = sort.Search(len(skeletons), func(i int) bool { return skeletons[i].tags[6][0] > offset[0] }) - 1
				if chapter >= 0 {
					at := offset[0] - skeletons[chapter].tags[6][0]
					chapterStart = at == 0
					if !chapterStart {
						anchor = addAnchor(chapter, at)
					}
				}
			}
			if anchor == "" && !chapterStart {
				continue
			}
			depth := 0
			if len(level) != 0 {
				depth = min(level[0], 32)
			}
			title := html.UnescapeString(labels[name[0]])
			if titles[chapter] == "" {
				titles[chapter] = title
			}
			doc.TOC = append(doc.TOC, book.TOCEntry{Title: title, Chapter: chapter, Anchor: anchor, Level: depth})
		}
	}
	for _, section := range sections {
		if err := walkKF8HTML(ctx, section, func(tokens *html.Tokenizer, kind html.TokenType, _ int) {
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				return
			}
			tag, more := tokens.TagName()
			if !bytes.Equal(tag, []byte("a")) {
				return
			}
			for more {
				key, value, next := tokens.TagAttr()
				more = next
				if bytes.Equal(key, []byte("href")) {
					if fragment, offset, ok := kf8Link(string(value)); ok && numAnchors <= maxKF8Entries {
						addTarget(fragment, offset)
					}
				}
			}
		}); err != nil {
			return err
		}
		if numAnchors > maxKF8Entries {
			return fmt.Errorf("%w: ссылки Kindle KF8", format.ErrLimit)
		}
	}
	noTOC := len(doc.TOC) == 0
	for i, section := range sections {
		id := fmt.Sprintf("c%d", i)
		markup, err := insertKF8Anchors(ctx, section, anchors[i])
		if err != nil {
			return err
		}
		safe, blocks, err := content.HTML(ctx, p.decoded(markup), content.HTMLPolicy{
			Prefix: id, SVGImage: true,
			Image: func(src string) string {
				value, ok := strings.CutPrefix(src, "kindle:embed:")
				last, _, _ := strings.Cut(value, "?")
				if number, e := strconv.ParseUint(last, 32, 32); ok && e == nil && number > 0 {
					if resource := imageAt(int64(number) - 1); resource != "" {
						return "bookres://" + resource
					}
				}
				return ""
			},
			Link: func(href string) string {
				if strings.HasPrefix(href, "#") {
					return href
				}
				fragment, offset, ok := kf8Link(href)
				if !ok {
					return ""
				}
				target, exists := positions[fragment]
				if !exists || offset > target.length || !anchors[target.chapter][target.offset+offset] {
					return ""
				}
				return fmt.Sprintf("bookchapter://%d#%s", target.chapter, kf8Anchor(target.offset+offset))
			},
		})
		if err != nil {
			return err
		}
		title := titles[i]
		if title == "" && len(blocks) > 0 && blocks[0].Kind == "heading" {
			title = blocks[0].Text
		}
		if title == "" {
			title = fmt.Sprintf("Часть %d", i+1)
		}
		doc.Chapters = append(doc.Chapters, book.Chapter{ID: id, Title: title, HTML: safe, Blocks: blocks})
		if noTOC {
			doc.TOC = append(doc.TOC, book.TOCEntry{Title: title, Chapter: i})
		}
	}
	return ctx.Err()
}

func assembleKF8(ctx context.Context, raw []byte, skeletons, fragments []indexRow, limit int64) ([][]byte, map[int]kf8Span, error) {
	if len(skeletons) == 0 {
		return nil, nil, kf8Invalid
	}
	sections := make([][]byte, 0, len(skeletons))
	positions := make(map[int]kf8Span, len(fragments))
	used, nextFragment := int64(0), 0
	for c, skeleton := range skeletons {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		count, segment := skeleton.tags[1], skeleton.tags[6]
		if len(count) == 0 || len(segment) != 2 || count[0] > len(fragments)-nextFragment {
			return nil, nil, kf8Invalid
		}
		start, length := segment[0], segment[1]
		if start > len(raw) || length > len(raw)-start || c > 0 && start <= skeletons[c-1].tags[6][0] {
			return nil, nil, kf8Invalid
		}
		base := raw[start : start+length]
		chunks := raw[start+length:]
		var section []byte
		cursor := 0
		for _, fragment := range fragments[nextFragment : nextFragment+count[0]] {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			fid, span := fragment.tags[4], fragment.tags[6]
			position, err := strconv.Atoi(fragment.name)
			if err != nil || position < start || len(fid) != 1 || len(span) != 2 || span[0] > len(chunks) || span[1] > len(chunks)-span[0] {
				return nil, nil, kf8Invalid
			}
			insert := position - start
			if insert < len(section) || insert-len(section) > len(base)-cursor {
				return nil, nil, kf8Invalid
			}
			if _, duplicate := positions[fid[0]]; duplicate {
				return nil, nil, kf8Invalid
			}
			if used+int64(insert)+int64(span[1]) > limit {
				return nil, nil, fmt.Errorf("%w: разделы Kindle KF8", format.ErrLimit)
			}
			end := cursor + insert - len(section)
			section = append(section, base[cursor:end]...)
			section = append(section, chunks[span[0]:span[0]+span[1]]...)
			positions[fid[0]] = kf8Span{chapter: c, offset: insert, length: span[1]}
			cursor = end
		}
		used += int64(len(section)) + int64(len(base)-cursor)
		if used > limit {
			return nil, nil, fmt.Errorf("%w: разделы Kindle KF8", format.ErrLimit)
		}
		sections = append(sections, append(section, base[cursor:]...))
		nextFragment += count[0]
	}
	if nextFragment != len(fragments) {
		return nil, nil, kf8Invalid
	}
	return sections, positions, nil
}

func kf8Link(href string) (int, int, bool) {
	field, ok := strings.CutPrefix(href, "kindle:pos:fid:")
	if !ok {
		return 0, 0, false
	}
	fid, off, ok := strings.Cut(field, ":off:")
	fragment, e1 := strconv.ParseUint(fid, 32, 31)
	offset, e2 := strconv.ParseUint(off, 32, 31)
	return int(fragment), int(offset), ok && e1 == nil && e2 == nil
}

func kf8Anchor(offset int) string { return "kf8-" + strconv.Itoa(offset) }

func walkKF8HTML(ctx context.Context, markup []byte, visit func(*html.Tokenizer, html.TokenType, int)) error {
	tokens := html.NewTokenizer(content.Reader{Context: ctx, Source: bytes.NewReader(markup)})
	for offset := 0; ; {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			if errors.Is(tokens.Err(), io.EOF) {
				return ctx.Err()
			}
			return tokens.Err()
		}
		visit(tokens, kind, offset)
		offset += len(tokens.Raw())
	}
}

func insertKF8Anchors(ctx context.Context, markup []byte, anchors map[int]bool) ([]byte, error) {
	if len(anchors) == 0 {
		return markup, nil
	}
	positions := make([]int, 0, len(anchors))
	for offset := range anchors {
		positions = append(positions, offset)
	}
	slices.Sort(positions)
	var output bytes.Buffer
	last, index := 0, 0
	err := walkKF8HTML(ctx, markup, func(tokens *html.Tokenizer, kind html.TokenType, offset int) {
		if index == len(positions) || positions[index] >= offset+len(tokens.Raw()) {
			return
		}
		output.Write(markup[last:offset])
		last = offset
		for index < len(positions) && positions[index] < offset+len(tokens.Raw()) {
			fmt.Fprintf(&output, "<span id=\"%s\"></span>", kf8Anchor(positions[index]))
			index++
		}
	})
	if err != nil {
		return nil, err
	}
	output.Write(markup[last:])
	return output.Bytes(), nil
}
