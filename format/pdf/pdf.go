// Package pdf использует явно заданные команды Poppler для реальных страниц и текста PDF.
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"libreshelf/book"
	"libreshelf/format"
	"libreshelf/format/internal/content"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Handler отделяет извлечение текста от графического отображения фиксированных страниц.
type Handler struct{ options format.Options }

func New(o format.Options) *Handler   { return &Handler{options: o.WithDefaults()} }
func (*Handler) ID() string           { return "pdf" }
func (*Handler) Extensions() []string { return []string{".pdf"} }
func (h *Handler) Capabilities() book.Capabilities {
	_, info := exec.LookPath(h.options.PDFInfoCommand)
	_, text := exec.LookPath(h.options.PDFTextCommand)
	_, render := exec.LookPath(h.options.PDFRenderCommand)
	return book.Capabilities{Metadata: info == nil, Text: text == nil, FixedLayout: true, Images: render == nil, PageRendering: render == nil}
}

type information struct {
	metadata book.Metadata
	pages    int
}

func (h *Handler) info(ctx context.Context, name string) (information, string, error) {
	f, err := content.OpenFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return information{}, "", err
	}
	f.Close()
	absolute, err := filepath.Abs(name)
	if err != nil {
		return information{}, "", err
	}
	raw, err := h.run(ctx, h.options.PDFInfoCommand, []string{"-isodates", absolute}, 1<<20)
	if err != nil {
		return information{}, "", fmt.Errorf("pdfinfo: %w", err)
	}
	values := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	pages, err := strconv.Atoi(values["Pages"])
	if err != nil || pages < 1 {
		return information{}, "", fmt.Errorf("%w: PDF не сообщает число страниц", format.ErrMalformed)
	}
	if pages > h.options.MaxPages || pages > h.options.MaxChapters {
		return information{}, "", fmt.Errorf("%w: PDF содержит %d страниц", format.ErrLimit, pages)
	}
	m := book.Metadata{Title: values["Title"], Description: values["Subject"]}
	if values["Author"] != "" {
		m.Authors = []string{values["Author"]}
	}
	if date := values["CreationDate"]; len(date) >= 4 {
		if _, e := strconv.Atoi(date[:4]); e == nil {
			m.Year = date[:4]
		}
	}
	return information{metadata: m, pages: pages}, absolute, nil
}
func (h *Handler) Inspect(ctx context.Context, name string) (book.Metadata, error) {
	info, absolute, err := h.info(ctx, name)
	if err != nil {
		return book.Metadata{}, err
	}
	text, _ := h.run(ctx, h.options.PDFTextCommand,
		[]string{"-f", "1", "-l", strconv.Itoa(min(info.pages, metadataPages)), "-enc", "UTF-8", "-eol", "unix", "-layout", absolute, "-"},
		min(h.options.MaxResourceBytes, 256<<10))
	return applyPrintedImprint(info.metadata, name, string(text)), ctx.Err()
}

func (h *Handler) Open(ctx context.Context, name string) (*book.Document, error) {
	raw, err := content.ReadFile(ctx, name, h.options.MaxFileBytes)
	if err != nil {
		return nil, err
	}
	info, absolute, err := h.info(ctx, name)
	if err != nil {
		return nil, err
	}
	d := &book.Document{Metadata: info.metadata, Format: h.ID(), ContentID: content.ContentID(raw), Capabilities: h.Capabilities(), Pages: info.pages, Resources: make(map[string]book.Resource)}
	d.TOC = ReadOutline(ctx, bytes.NewReader(raw), d.Pages)
	d.Capabilities.TOC = len(d.TOC) > 0
	d.Capabilities.Text = false
	extracted, err := h.run(ctx, h.options.PDFTextCommand, []string{"-enc", "UTF-8", "-eol", "unix", "-layout", absolute, "-"}, h.options.MaxFileBytes)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		d.TextError = err
		d.Warnings = append(d.Warnings, "Текст PDF не извлечён: "+err.Error())
	}
	d.Metadata = applyPrintedImprint(info.metadata, name, string(extracted))
	pages := strings.Split(string(extracted), "\f")
	for i := 0; i < info.pages; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text := ""
		if i < len(pages) {
			text = strings.Trim(pages[i], "\r\n")
		}
		chapter := book.Chapter{ID: fmt.Sprintf("page-%d", i+1), Title: fmt.Sprintf("Страница %d", i+1)}
		if strings.TrimSpace(text) != "" {
			safe, blocks, e := content.HTML(ctx, "<pre>"+html.EscapeString(text)+"</pre>", content.HTMLPolicy{Prefix: chapter.ID})
			if e != nil {
				return nil, e
			}
			chapter.HTML = safe
			chapter.Blocks = blocks
			d.Capabilities.Text = true
		}
		d.Chapters = append(d.Chapters, chapter)
	}
	if !d.Capabilities.Text {
		message := "PDF не содержит доступного текстового слоя. Доступны графические страницы; поиск по скану требует отдельного OCR."
		if err != nil {
			message = "Текстовый слой PDF не получен из-за ошибки извлечения; графический просмотр остаётся доступным."
		}
		d.Warnings = append(d.Warnings, message)
	}
	if d.Capabilities.PageRendering {
		cover, e := h.previewCover(ctx, absolute)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			d.Warnings = append(d.Warnings, "Предпросмотр первой страницы PDF не получен: "+e.Error())
		} else {
			d.Resources[cover.ID] = cover
			d.Metadata.CoverID = cover.ID
			d.Warnings = append(d.Warnings, "Изображение обложки — предпросмотр первой страницы PDF.")
		}
	}
	return d, ctx.Err()
}

// PreviewCover извлекает ограниченный растровый предпросмотр первой физической страницы.
func (h *Handler) PreviewCover(ctx context.Context, name string) (book.Resource, error) {
	_, absolute, err := h.info(ctx, name)
	if err != nil {
		return book.Resource{}, err
	}
	return h.previewCover(ctx, absolute)
}

func (h *Handler) previewCover(ctx context.Context, absolute string) (book.Resource, error) {
	image, _, err := h.render(ctx, absolute, 1, 72)
	if err != nil {
		return book.Resource{}, err
	}
	resources := content.NewResourceSet(h.options)
	id, err := resources.AddImage(image)
	return resources.Values[id], err
}

// RenderPage принимает номер физической страницы от единицы; нулевой DPI означает 120.
func (h *Handler) RenderPage(ctx context.Context, name string, page, dpi int) ([]byte, string, error) {
	if page < 1 {
		return nil, "", errors.New("номер страницы PDF должен быть положительным")
	}
	info, absolute, err := h.info(ctx, name)
	if err != nil {
		return nil, "", err
	}
	if page > info.pages {
		return nil, "", fmt.Errorf("страница %d отсутствует; всего %d", page, info.pages)
	}
	return h.render(ctx, absolute, page, dpi)
}
func (h *Handler) render(ctx context.Context, absolute string, page, dpi int) ([]byte, string, error) {
	if dpi == 0 {
		dpi = 120
	}
	if dpi < 16 || dpi > 600 {
		return nil, "", errors.New("DPI PDF должен находиться в диапазоне 16–600")
	}
	details, e := h.run(ctx, h.options.PDFInfoCommand, []string{"-f", strconv.Itoa(page), "-l", strconv.Itoa(page), absolute}, 1<<20)
	if e != nil {
		return nil, "", e
	}
	match := pageDimensions.FindSubmatch(details)
	if len(match) != 3 {
		return nil, "", fmt.Errorf("%w: не определены размеры PDF-страницы", format.ErrMalformed)
	}
	width, e1 := strconv.ParseFloat(string(match[1]), 64)
	height, e2 := strconv.ParseFloat(string(match[2]), 64)
	if e1 != nil || e2 != nil || width <= 0 || height <= 0 || math.IsInf(width, 0) || math.IsInf(height, 0) {
		return nil, "", fmt.Errorf("%w: размеры PDF-страницы", format.ErrMalformed)
	}
	scale := int(math.Min(4096, math.Ceil(math.Max(width, height)*float64(dpi)/72)))
	if scale < 1 {
		scale = 1
	}
	args := []string{"-png", "-singlefile", "-cropbox", "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-r", strconv.Itoa(dpi), "-scale-to", strconv.Itoa(scale), absolute}
	raw, err := h.run(ctx, h.options.PDFRenderCommand, args, h.options.MaxResourceBytes)
	if err != nil {
		return nil, "", fmt.Errorf("pdftoppm: %w", err)
	}
	if len(raw) < 8 || !bytes.Equal(raw[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return nil, "", fmt.Errorf("%w: Poppler вернул не PNG", format.ErrMalformed)
	}
	return raw, "image/png", nil
}

var pageDimensions = regexp.MustCompile(`(?m)^Page(?:\s+\d+)?\s+size:\s*([0-9.]+)\s+x\s+([0-9.]+)`)

type output struct {
	mu       sync.Mutex
	buffer   bytes.Buffer
	limit    int64
	overflow bool
	cancel   context.CancelFunc
	discard  bool
}

func (w *output) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	remaining := w.limit - int64(w.buffer.Len())
	if remaining < 0 {
		remaining = 0
	}
	if int64(len(p)) <= remaining {
		return w.buffer.Write(p)
	}
	if remaining > 0 {
		w.buffer.Write(p[:remaining])
	}
	w.overflow = true
	if w.discard {
		return n, nil
	}
	if w.cancel != nil {
		w.cancel()
	}
	return int(remaining), format.ErrLimit
}
func (h *Handler) run(ctx context.Context, command string, args []string, limit int64) ([]byte, error) {
	return runBoundedCommand(ctx, h.options.PDFTimeout, command, args, limit, nil)
}

func runBoundedCommand(ctx context.Context, timeout time.Duration, command string, args []string, limit int64, input io.Reader, env ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	processCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stdout := &output{limit: limit, cancel: cancel}
	stderr := &output{limit: 8192, discard: true}
	cmd := exec.CommandContext(processCtx, command, args...)
	cmd.Env = append(append(os.Environ(), "LC_ALL=C", "LANG=C"), env...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = input
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.overflow {
		return nil, fmt.Errorf("%w: вывод PDF-команды", format.ErrLimit)
	}
	if processCtx.Err() != nil {
		return nil, processCtx.Err()
	}
	if err != nil {
		message := strings.TrimSpace(stderr.buffer.String())
		if len(message) > 700 {
			message = message[:700]
		}
		if message != "" {
			return nil, fmt.Errorf("%w: %s", err, message)
		}
		return nil, err
	}
	return io.ReadAll(bytes.NewReader(stdout.buffer.Bytes()))
}
