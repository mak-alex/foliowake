package format

import "time"

// WithDefaults возвращает копию настроек с конечными пределами по умолчанию.
func (o Options) WithDefaults() Options {
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = 256 << 20
	}
	if o.MaxResourceBytes <= 0 {
		o.MaxResourceBytes = 16 << 20
	}
	if o.MaxTotalResourceBytes <= 0 {
		o.MaxTotalResourceBytes = 64 << 20
	}
	if o.MaxArchiveEntries <= 0 {
		o.MaxArchiveEntries = 20000
	}
	if o.MaxChapters <= 0 {
		o.MaxChapters = 10000
	}
	if o.MaxPages <= 0 {
		o.MaxPages = 10000
	}
	if o.PDFTimeout <= 0 {
		o.PDFTimeout = 45 * time.Second
	}
	if o.PDFInfoCommand == "" {
		o.PDFInfoCommand = "pdfinfo"
	}
	if o.PDFTextCommand == "" {
		o.PDFTextCommand = "pdftotext"
	}
	if o.PDFRenderCommand == "" {
		o.PDFRenderCommand = "pdftoppm"
	}
	return o
}
