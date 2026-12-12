package mobi

import (
	"context"
	"fmt"

	"libreshelf/format"
)

const huffCompression = 0x4448

func (p *publication) text(ctx context.Context, limit int64) (string, error) {
	var huff *dictionary
	if p.compression == huffCompression {
		var err error
		huff, err = p.dictionary(ctx)
		if err != nil {
			return "", err
		}
	}
	output := make([]byte, 0, min(p.textLength, 1<<20))
	for i := 1; i <= p.recordCount; i++ {
		data, err := p.record(ctx, i, min(limit, 1<<20))
		if err != nil {
			return "", err
		}
		data, err = stripTail(data, p.trailing)
		if err != nil {
			return "", err
		}
		remaining := int(limit) - len(output)
		switch p.compression {
		case 2:
			data, err = palmDOC(data, min(remaining, 65536))
		case huffCompression:
			data, err = huff.decode(ctx, data, min(remaining, 65536), 0)
		}
		if err != nil {
			return "", err
		}
		if len(data) > remaining {
			return "", fmt.Errorf("%w: распакованный текст MOBI", format.ErrLimit)
		}
		output = append(output, data...)
	}
	if len(output) < p.textLength {
		return "", invalid
	}
	text := p.decoded(output[:p.textLength])
	if int64(len(text)) > limit {
		return "", fmt.Errorf("%w: декодированный текст MOBI", format.ErrLimit)
	}
	return text, ctx.Err()
}

func stripTail(data []byte, flags uint16) ([]byte, error) {
	for entries := flags >> 1; entries != 0; entries >>= 1 {
		if entries&1 == 0 {
			continue
		}
		size := 0
		width := 0
		for i := range min(4, len(data)) {
			digit := data[len(data)-i-1]
			size |= int(digit&0x7f) << (7 * i)
			if digit&0x80 != 0 {
				width = i + 1
				break
			}
		}
		if width == 0 || size < width || size > len(data) {
			return nil, invalid
		}
		data = data[:len(data)-size]
	}
	if flags&1 != 0 {
		if len(data) == 0 {
			return nil, invalid
		}
		size := int(data[len(data)-1]&3) + 1
		if size > len(data) {
			return nil, invalid
		}
		data = data[:len(data)-size]
	}
	return data, nil
}

func palmDOC(data []byte, limit int) ([]byte, error) {
	out := make([]byte, 0, min(len(data)*2, limit))
	for i := 0; i < len(data); {
		b := data[i]
		i++
		switch {
		case b > 0 && b <= 8:
			end := i + int(b)
			if end > len(data) {
				return nil, invalid
			}
			out = append(out, data[i:end]...)
			i = end
		case b <= 127:
			out = append(out, b)
		case b >= 192:
			out = append(out, ' ', b^0x80)
		default:
			if i == len(data) {
				return nil, invalid
			}
			value := int(b&0x3f)<<8 | int(data[i])
			i++
			distance, count := value>>3, (value&7)+3
			if distance == 0 || distance > len(out) {
				return nil, invalid
			}
			for range count {
				out = append(out, out[len(out)-distance])
			}
		}
		if len(out) > limit {
			return nil, fmt.Errorf("%w: запись PalmDOC", format.ErrLimit)
		}
	}
	return out, nil
}
