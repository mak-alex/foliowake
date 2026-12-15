// Package djvu использует установленный DjVuLibre или встроенный Android-декодер для автономных DjVu.
package djvu

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"html"
	"image"
	"image/png"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Handler struct {
	options format.Options
	raster  string
	text    string
	slot    chan struct{}
}

func New(options format.Options, dir string) (*Handler, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("укажите абсолютный путь к инструментам DjVuLibre")
	}
	raster, err := exec.LookPath(filepath.Join(dir, "ddjvu"))
	if err != nil {
		return nil, fmt.Errorf("установите DjVuLibre (ddjvu): %w", err)
	}
	text, err := exec.LookPath(filepath.Join(dir, "djvutxt"))
	if err != nil {
		return nil, fmt.Errorf("установите DjVuLibre (djvutxt): %w", err)
	}
	return &Handler{options: options.WithDefaults(), raster: raster, text: text}, nil
}

// ExecutableHandler использует установленный Android-декодер.
type ExecutableHandler struct {
	*Handler
}

func NewExecutable(options format.Options, program string) (*ExecutableHandler, error) {
	if !filepath.IsAbs(program) {
		return nil, fmt.Errorf("декодер DjVu не установлен")
	}
	checked, err := exec.LookPath(program)
	if err != nil {
		return nil, err
	}
	return &ExecutableHandler{Handler: &Handler{options: options.WithDefaults(), raster: checked, text: checked, slot: make(chan struct{}, 1)}}, nil
}

func (*Handler) ID() string           { return "djvu" }
func (*Handler) Extensions() []string { return []string{".djvu", ".djv"} }
func (*Handler) Capabilities() book.Capabilities {
	return book.Capabilities{Metadata: true, Text: true, TOC: true, Images: true, PageRendering: true, FixedLayout: true}
}

type decoderInput struct {
	*os.File
	snapshot bool
}

func (f decoderInput) Close() {
	name := f.Name()
	_ = f.File.Close()
	if f.snapshot {
		_ = os.Remove(name)
	}
}

func (h *Handler) input(ctx context.Context, filename string) (decoderInput, int64, int, error) {
	f, err := content.OpenFile(ctx, filename, h.options.MaxFileBytes)
	if err != nil {
		return decoderInput{}, 0, 0, err
	}
	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return decoderInput{}, 0, 0, err
	}
	input := decoderInput{File: f}
	size := stat.Size()
	limit, components := min(h.options.MaxPages, h.options.MaxChapters), h.options.MaxArchiveEntries
	pages, err := pageCount(ctx, input, size, limit, components, nil)
	if err == errSharedDirectory {
		// Декодер должен получить те же байты, по которым проверены ссылки.
		snapshot, copyErr := os.CreateTemp("", "foliowake-djvu-*")
		if copyErr == nil {
			input = decoderInput{File: snapshot, snapshot: true}
			var written int64
			written, copyErr = io.Copy(snapshot, content.Reader{Context: ctx, Source: io.NewSectionReader(f, 0, size)})
			if copyErr == nil && written != size {
				copyErr = format.ErrMalformed
			}
		}
		if snapshot != nil {
			_ = f.Close()
		}
		if copyErr == nil {
			pages, err = pageCount(ctx, input, size, limit, components, func(compressed io.Reader) ([]byte, error) {
				return h.decodeDirectory(ctx, compressed)
			})
		} else {
			err = copyErr
		}
	}
	if err != nil {
		input.Close()
		return decoderInput{}, 0, 0, err
	}
	return input, size, pages, nil
}

func (h *Handler) decodeDirectory(ctx context.Context, compressed io.Reader) ([]byte, error) {
	if h.slot != nil {
		return h.decode(ctx, h.raster, compressed, directoryLimit, "--decode-directory", "-")
	}
	program, err := exec.LookPath(filepath.Join(filepath.Dir(h.raster), "bzz"))
	if err != nil {
		return nil, fmt.Errorf("%w: установите DjVuLibre (bzz) для общих компонентов DjVu", format.ErrUnsupported)
	}
	return h.decode(ctx, program, compressed, directoryLimit, "-d", "-", "-")
}

func (h *Handler) Inspect(ctx context.Context, filename string) (book.Metadata, error) {
	file, _, _, err := h.input(ctx, filename)
	if err != nil {
		return book.Metadata{}, err
	}
	file.Close()
	return book.Metadata{Title: content.FileTitle(filename)}, ctx.Err()
}

func (h *ExecutableHandler) InspectWithCover(ctx context.Context, filename string, maxCoverBytes int64) (book.Metadata, book.Resource, error) {
	file, size, _, err := h.input(ctx, filename)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	defer file.Close()
	raw, err := h.render(ctx, io.NewSectionReader(file, 0, size), 1, 512)
	if err != nil {
		return book.Metadata{}, book.Resource{}, err
	}
	metadata := book.Metadata{Title: content.FileTitle(filename)}
	options := h.options
	if maxCoverBytes > 0 {
		options.MaxResourceBytes = min(options.MaxResourceBytes, maxCoverBytes)
	}
	resources := content.NewResourceSet(options)
	if int64(len(raw)) > options.MaxResourceBytes {
		return metadata, book.Resource{}, ctx.Err()
	}
	id, err := resources.AddImage(raw)
	metadata.CoverID = id
	return metadata, resources.Values[id], err
}

func (h *Handler) Open(ctx context.Context, filename string) (*book.Document, error) {
	file, size, pages, err := h.input(ctx, filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stream := func() io.Reader { return io.NewSectionReader(file, 0, size) }
	coverRaw, err := h.render(ctx, stream(), 1, 512)
	if err != nil {
		return nil, err
	}
	resources := content.NewResourceSet(h.options)
	cover, err := resources.AddImage(coverRaw)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, content.Reader{Context: ctx, Source: stream()}); err != nil {
		return nil, err
	}
	doc := &book.Document{Format: h.ID(), Pages: pages, ContentID: fmt.Sprintf("sha256:%x", hash.Sum(nil)),
		Metadata: book.Metadata{Title: content.FileTitle(filename), CoverID: cover}, Resources: resources.Values, Capabilities: h.Capabilities()}
	doc.Capabilities.Text = false
	text, err := h.decode(ctx, h.text, stream(), min(h.options.MaxFileBytes, 8<<20), "--detail=page", "-")
	if err == nil {
		err = readTextPages(ctx, doc, string(text))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		doc.TextError = err
		doc.Warnings = append(doc.Warnings, "Текстовый слой DjVu не прочитан; страницы доступны.")
		doc.Chapters = nil
		doc.Capabilities.Text = false
	}
	if !doc.Capabilities.Text && err == nil {
		doc.Warnings = append(doc.Warnings, "DjVu не содержит текстового слоя; доступны графические страницы.")
	}
	for i := range pages {
		title := fmt.Sprintf("Страница %d", i+1)
		doc.TOC = append(doc.TOC, book.TOCEntry{Title: title, Chapter: i})
		if len(doc.Chapters) <= i {
			doc.Chapters = append(doc.Chapters, book.Chapter{})
		}
		doc.Chapters[i].ID, doc.Chapters[i].Title = fmt.Sprintf("p%d", i+1), title
	}
	return doc, ctx.Err()
}

func (h *Handler) RenderPage(ctx context.Context, filename string, page, dpi int) ([]byte, string, error) {
	file, size, pages, err := h.input(ctx, filename)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	if page < 1 || page > pages {
		return nil, "", fmt.Errorf("страница %d отсутствует; всего %d", page, pages)
	}
	if dpi == 0 {
		dpi = 120
	}
	if dpi < 36 || dpi > 240 {
		return nil, "", format.ErrLimit
	}
	raw, err := h.render(ctx, io.NewSectionReader(file, 0, size), page, min(2048, dpi*10))
	return raw, "image/png", err
}

func (h *Handler) render(ctx context.Context, input io.Reader, page, edge int) ([]byte, error) {
	size := strconv.Itoa(edge)
	ppm, err := h.decode(ctx, h.raster, input, int64(3*edge*edge+64), "-format=ppm", "-page="+strconv.Itoa(page), "-size="+size+"x"+size, "-", "-")
	if err != nil {
		return nil, err
	}
	width, height, bitmap, err := ppmPixels(ppm, edge)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := range width * height {
		copy(img.Pix[4*i:4*i+3], bitmap[3*i:3*i+3])
		img.Pix[4*i+3] = 255
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img); err != nil {
		return nil, err
	}
	if int64(out.Len()) > h.options.MaxResourceBytes {
		return nil, format.ErrLimit
	}
	return out.Bytes(), ctx.Err()
}

func ppmPixels(raw []byte, edge int) (int, int, []byte, error) {
	kind, raw, _ := bytes.Cut(raw, []byte("\n"))
	dimensions, raw, _ := bytes.Cut(raw, []byte("\n"))
	maxValue, pixels, _ := bytes.Cut(raw, []byte("\n"))
	fields := bytes.Fields(dimensions)
	if string(kind) != "P6" || string(maxValue) != "255" || len(fields) != 2 {
		return 0, 0, nil, format.ErrMalformed
	}
	width, e1 := strconv.Atoi(string(fields[0]))
	height, e2 := strconv.Atoi(string(fields[1]))
	if e1 != nil || e2 != nil || width < 1 || height < 1 || width > edge || height > edge || len(pixels) != 3*width*height {
		return 0, 0, nil, format.ErrMalformed
	}
	return width, height, pixels, nil
}

func (h *Handler) decode(ctx context.Context, command string, input io.Reader, limit int64, args ...string) ([]byte, error) {
	if h.slot != nil {
		select {
		case h.slot <- struct{}{}:
			defer func() { <-h.slot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(deadline, command, args...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = input
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, fmt.Errorf("запустите DjVuLibre: %w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(stdout, limit+1))
	overflow := int64(len(raw)) > limit
	if overflow || readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if overflow {
		return nil, format.ErrLimit
	}
	if err := deadline.Err(); err != nil {
		return nil, err
	}
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return nil, fmt.Errorf("DjVuLibre не смог прочитать документ: %w", waitErr)
	}
	return raw, nil
}

func readTextPages(ctx context.Context, doc *book.Document, raw string) error {
	for i := range doc.Pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw = strings.TrimSpace(raw)
		chapter := book.Chapter{}
		if rest, ok := strings.CutPrefix(raw, "()"); ok {
			raw = rest
		} else {
			start := strings.IndexByte(raw, '"')
			if !strings.HasPrefix(raw, "(page ") || start < 0 {
				return format.ErrMalformed
			}
			var end int
			for end = start + 1; end < len(raw) && raw[end] != '"'; end++ {
				if raw[end] == '\\' {
					end++
				}
			}
			if end >= len(raw) {
				return format.ErrMalformed
			}
			value, err := strconv.Unquote(raw[start : end+1])
			rest, closed := strings.CutPrefix(strings.TrimSpace(raw[end+1:]), ")")
			if err != nil || !closed {
				return format.ErrMalformed
			}
			raw = rest
			if text := strings.TrimSpace(value); text != "" {
				chapter.HTML, chapter.Blocks, err = content.HTML(ctx, "<pre>"+html.EscapeString(text)+"</pre>", content.HTMLPolicy{Prefix: fmt.Sprintf("p%d", i+1)})
				if err != nil {
					return err
				}
				doc.Capabilities.Text = true
			}
		}
		doc.Chapters = append(doc.Chapters, chapter)
	}
	if strings.TrimSpace(raw) != "" {
		return format.ErrMalformed
	}
	return nil
}
