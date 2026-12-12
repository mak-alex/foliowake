//go:build !android || !arm64 || !cgo || !libreshelf_phonon

package phononandroid

import (
	"context"
	"errors"
)

func Supported() bool {
	return false
}

func Release() {}

func Synthesize(context.Context, string, []string, string) error {
	return errors.ErrUnsupported
}
