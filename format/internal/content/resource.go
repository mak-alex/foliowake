package content

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"libreshelf/book"
	"libreshelf/format"
)

// ResourceSet учитывает общий объём растровых изображений и устраняет повторные копии.
type ResourceSet struct {
	Values  map[string]book.Resource
	Used    int64
	Options format.Options
}

func NewResourceSet(o format.Options) *ResourceSet {
	return &ResourceSet{Values: make(map[string]book.Resource), Options: o.WithDefaults()}
}

// AddImage принимает только проверенные растровые изображения без активного содержимого.
func (s *ResourceSet) AddImage(data []byte) (string, error) {
	if int64(len(data)) > s.Options.MaxResourceBytes {
		return "", fmt.Errorf("%w: изображение", format.ErrLimit)
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("неподдерживаемое или повреждённое растровое изображение: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 100000000 {
		return "", fmt.Errorf("%w: размеры изображения", format.ErrLimit)
	}
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	if _, ok := s.Values[id]; ok {
		return id, nil
	}
	if s.Used+int64(len(data)) > s.Options.MaxTotalResourceBytes {
		return "", fmt.Errorf("%w: суммарный объём изображений", format.ErrLimit)
	}
	mime := "image/" + kind
	s.Values[id] = book.Resource{ID: id, MIME: mime, Data: data}
	s.Used += int64(len(data))
	return id, nil
}
