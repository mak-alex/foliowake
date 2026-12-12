package metadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"sync"
	"time"

	"libreshelf/source"
)

var ErrAbsent = errors.New("запись не найдена")

// Remote ограничивает размер ответов и частоту обращений к одному провайдеру.
type Remote struct {
	client   *http.Client
	name     string
	interval time.Duration
	maxBytes int64
	mu       sync.Mutex
	next     time.Time
}

func NewRemote(name string, client *http.Client, interval time.Duration, maxBytes int64) *Remote {
	if interval <= 0 {
		interval = 1200 * time.Millisecond
	}
	if maxBytes <= 0 {
		maxBytes = 8 << 20
	}
	timeout := 30 * time.Second
	if client != nil && client.Timeout > 0 {
		timeout = client.Timeout
	}
	return &Remote{client: source.NewHTTPClient(client, timeout), name: name, interval: interval, maxBytes: maxBytes}
}

func (r *Remote) wait(ctx context.Context) error {
	for ctx.Err() == nil {
		r.mu.Lock()
		delay := time.Until(r.next)
		if delay <= 0 {
			r.next = time.Now().Add(r.interval)
			r.mu.Unlock()
			return nil
		}
		r.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	return ctx.Err()
}

func (r *Remote) Fetch(ctx context.Context, address string) ([]byte, error) {
	if _, err := source.ValidateHTTPURL(address); err != nil {
		return nil, err
	}
	if err := r.wait(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LibreShelf/0.1 (personal library metadata)")
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrAbsent
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", r.name, res.StatusCode)
	}
	if res.ContentLength > r.maxBytes {
		return nil, source.ErrLimitExceeded
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, r.maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > r.maxBytes {
		return nil, source.ErrLimitExceeded
	}
	if len(data) == 0 {
		return nil, ErrAbsent
	}
	return data, nil
}

// CoverMIME проверяет размеры и фактический формат ответа, полученного от провайдера.
func CoverMIME(data []byte) (string, error) {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if size.Width < 2 || size.Height < 2 || int64(size.Width)*int64(size.Height) > 40_000_000 {
		return "", errors.New("недопустимый размер обложки")
	}
	return "image/" + format, nil
}
