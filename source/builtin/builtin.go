// Package builtin явно собирает стандартные источники без скрытых регистраций через init.
package builtin

import (
	"libreshelf/source"
	"libreshelf/source/files"
	"libreshelf/source/inpx"
	"libreshelf/source/opds"
	"net/http"
	"time"
)

// Options передаёт общую сетевую политику приложения стандартным источникам.
type Options struct {
	HTTPClient        *http.Client
	Timeout           time.Duration
	MaxOPDSPages      int
	MaxArchiveEntries int
	MaxFeedBytes      int64
}

// NewRegistry возвращает реестр локальных файлов, INPX и OPDS.
func NewRegistry(options ...Options) *source.Registry {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}
	return source.NewRegistry(files.New(files.Options{MaxArchiveEntries: opts.MaxArchiveEntries}), inpx.New(), opds.New(opds.Options{HTTPClient: opts.HTTPClient, Timeout: opts.Timeout, MaxPages: opts.MaxOPDSPages, MaxFeedBytes: opts.MaxFeedBytes}))
}
