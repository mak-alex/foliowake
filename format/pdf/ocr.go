package pdf

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"libreshelf/book"
	"libreshelf/format"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	tesseractCommand = "tesseract"
	ocrProbeTimeout  = 5 * time.Second
	ocrPageTimeout   = 30 * time.Second
	ocrMaxDimension  = 4096
	ocrMaxWordBytes  = 512
)

func OCRLanguages(ctx context.Context) ([]string, error) {
	result, err := runBoundedCommand(ctx, ocrProbeTimeout, tesseractCommand, []string{"--list-langs"}, 64<<10, nil)
	if err != nil {
		return nil, err
	}
	var languages []string
	for line := range strings.SplitSeq(string(result), "\n") {
		switch strings.TrimSpace(line) {
		case "eng":
			languages = append(languages, "en")
		case "rus":
			languages = append(languages, "ru")
		}
	}
	return languages, nil
}

func OCRVersion(ctx context.Context) (string, error) {
	result, err := runBoundedCommand(ctx, ocrProbeTimeout, tesseractCommand, []string{"--version"}, 8<<10, nil)
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(result), "\n")
	version := strings.TrimSpace(first)
	if !strings.HasPrefix(version, "tesseract ") {
		return "", errors.New("не удалось определить версию Tesseract")
	}
	return version, nil
}

// RecognizePage возвращает текст и координаты в пикселях предоставленного растра.
func RecognizePage(ctx context.Context, language string, raster []byte) (book.PageText, error) {
	languageCode := map[string]string{"ru": "rus", "en": "eng", "ru+en": "rus+eng"}[language]
	if languageCode == "" {
		return book.PageText{}, errors.New("язык OCR должен быть ru, en или ru+en")
	}
	config, err := png.DecodeConfig(bytes.NewReader(raster))
	if err != nil {
		return book.PageText{}, fmt.Errorf("растр OCR: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > ocrMaxDimension || config.Height > ocrMaxDimension {
		return book.PageText{}, fmt.Errorf("%w: размеры растра OCR", format.ErrLimit)
	}
	args := []string{"stdin", "stdout", "-l", languageCode, "tsv"}
	result, err := runBoundedCommand(ctx, ocrPageTimeout, tesseractCommand, args, maxPageTextBytes, bytes.NewReader(raster), "OMP_THREAD_LIMIT=1")
	if err != nil {
		return book.PageText{}, fmt.Errorf("Tesseract: %w", err)
	}
	return parseOCRWords(ctx, result, config.Width, config.Height)
}

func parseOCRWords(ctx context.Context, data []byte, width, height int) (book.PageText, error) {
	const header = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext"
	scanner := bufio.NewScanner(bytes.NewReader(data))
	if !scanner.Scan() || scanner.Text() != header {
		return book.PageText{}, errors.New("Tesseract вернул некорректный заголовок TSV")
	}
	layer := book.PageText{Width: float64(width), Height: float64(height), Words: []book.PageTextWord{}}
	var line string
	var block, offset int
	var text strings.Builder
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return book.PageText{}, err
		}
		fields := strings.SplitN(scanner.Text(), "\t", 12)
		if len(fields) != 12 {
			return book.PageText{}, errors.New("Tesseract вернул некорректную строку TSV")
		}
		if fields[0] != "5" || strings.TrimSpace(fields[11]) == "" {
			continue
		}
		word := strings.Join(strings.Fields(fields[11]), " ")
		if len(layer.Words) >= maxPageWords || len(word) > ocrMaxWordBytes {
			return book.PageText{}, fmt.Errorf("%w: слова на странице OCR", format.ErrLimit)
		}
		if !utf8.ValidString(word) {
			return book.PageText{}, errors.New("Tesseract вернул текст вне UTF-8")
		}
		x, xErr := strconv.Atoi(fields[6])
		y, yErr := strconv.Atoi(fields[7])
		w, wErr := strconv.Atoi(fields[8])
		h, hErr := strconv.Atoi(fields[9])
		if xErr != nil || yErr != nil || wErr != nil || hErr != nil || x < 0 || y < 0 || w <= 0 || h <= 0 || w > width-x || h > height-y {
			return book.PageText{}, errors.New("Tesseract вернул координаты вне растра")
		}
		key := strings.Join(fields[1:5], "\t")
		if key != line {
			if text.Len() > 0 {
				layer.Blocks = append(layer.Blocks, text.String())
				text.Reset()
			}
			line = key
			block = len(layer.Blocks)
			offset = 0
		}
		if text.Len() > 0 {
			text.WriteByte(' ')
			offset++
		}
		index, start := block, offset
		layer.Words = append(layer.Words, book.PageTextWord{Text: word, Block: &index, Offset: &start,
			XMin: float64(x), YMin: float64(y), XMax: float64(x + w), YMax: float64(y + h)})
		text.WriteString(word)
		offset += utf8.RuneCountInString(word)
	}
	if err := scanner.Err(); err != nil {
		return book.PageText{}, err
	}
	if text.Len() > 0 {
		layer.Blocks = append(layer.Blocks, text.String())
	}
	return layer, ctx.Err()
}
