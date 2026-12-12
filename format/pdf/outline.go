package pdf

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"libreshelf/book"
)

const (
	outlineMaxBytes      = 64 << 20
	outlineMaxItems      = 512
	outlineMaxDepth      = 16
	outlineMaxTitleBytes = 2048
)

// ReadOutline связывает внутренние закладки PDF с физическими страницами.
func ReadOutline(ctx context.Context, file io.ReadSeeker, pages int) []book.TOCEntry {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	config := model.NewStatelessConfiguration()
	config.Offline = true
	config.Optimize = false
	config.Limits.MaxInputBytes = outlineMaxBytes
	config.Limits.MaxXRefEntries = 100_000
	config.Limits.MaxObjectCount = 100_000
	config.Limits.MaxObjectBytes = 4 << 20
	config.Limits.MaxStreamBytes = outlineMaxBytes
	config.Limits.MaxDecodeBytes = 16 << 20
	config.Limits.MaxRecursionDepth = 40
	document, err := api.ReadAndValidate(ctx, file, config)
	if err != nil {
		return nil
	}
	catalog, err := document.Catalog()
	if err != nil {
		return nil
	}
	root, err := document.DereferenceDict(catalog["Outlines"])
	if err != nil || root == nil || document.LocateNameTree("Dests", false) != nil {
		return nil
	}
	var toc []book.TOCEntry
	visited := make(map[types.IndirectRef]bool)
	var walk func(*types.IndirectRef, int)
	walk = func(next *types.IndirectRef, level int) {
		if level >= outlineMaxDepth {
			return
		}
		for next != nil && len(visited) < outlineMaxItems && ctx.Err() == nil {
			if visited[*next] {
				return
			}
			visited[*next] = true
			node, err := document.DereferenceDict(*next)
			if err != nil || node == nil {
				return
			}
			next = node.IndirectRefEntry("Next")
			title, _ := document.DereferenceText(node["Title"])
			title = strings.TrimSpace(title)
			page := outlinePage(ctx, document, node, pages)
			index := len(toc)
			if title != "" {
				for offset := range title {
					if offset >= outlineMaxTitleBytes {
						title = strings.Clone(title[:offset]) + "…"
						break
					}
				}
				toc = append(toc, book.TOCEntry{Title: title, Chapter: page - 1, Level: level})
			}
			walk(node.IndirectRefEntry("First"), level+1)
			if title != "" && page == 0 {
				if len(toc) == index+1 {
					toc = toc[:index]
				} else {
					// Ранее выпущенный клиент может перейти к первому доступному подразделу.
					toc[index].Chapter = toc[index+1].Chapter
					toc[index].Group = true
				}
			}
		}
	}
	walk(root.IndirectRefEntry("First"), 0)
	return toc
}

func outlinePage(ctx context.Context, document *model.Context, node types.Dict, pages int) int {
	target := node["Dest"]
	if target == nil {
		action, err := document.DereferenceDict(node["A"])
		if err != nil || action == nil {
			return 0
		}
		kind, _, err := document.DereferenceNameEntry(action, "S")
		if err != nil || kind == nil || kind.Value() != "GoTo" {
			return 0
		}
		target = action["D"]
	}
	target, err := document.Dereference(target)
	if err != nil || target == nil {
		return 0
	}
	destination, ok := target.(types.Array)
	if !ok {
		name, ok := target.(types.Name)
		key := name.Value()
		if !ok {
			key, err = model.Text(target)
			if err != nil {
				return 0
			}
		}
		destination, err = document.DereferenceDestArray(ctx, key)
		if err != nil {
			return 0
		}
	}
	if len(destination) == 0 {
		return 0
	}
	ref, ok := destination[0].(types.IndirectRef)
	if !ok {
		return 0
	}
	page, err := document.PageNumber(ctx, ref.ObjectNumber.Value())
	if err != nil || page < 1 || page > pages {
		return 0
	}
	return page
}
