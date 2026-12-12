package mobi

import (
	"context"
	"encoding/binary"
	"fmt"

	"libreshelf/format"
)

// Организация таблиц HUFF/CDIC сверена с реализацией Foliate-js (MIT).
// Уведомление об авторских правах приведено в docs/third_party/foliate-js/LICENSE.
type dictionary struct {
	prefix  [256]uint32
	min     [33]uint32
	max     [33]uint32
	phrases []phrase
	cached  int
}

type phrase struct {
	data []byte
	raw  bool
}

func (p *publication) dictionary(ctx context.Context) (*dictionary, error) {
	count := int(p.huffCount)
	if p.huffStart <= uint32(p.recordCount) || p.huffStart >= uint32(len(p.offsets)-p.start) || count < 2 || count > 1024 {
		return nil, invalid
	}
	first := p.start + int(p.huffStart)
	if first+count >= len(p.offsets) {
		return nil, invalid
	}
	head, err := p.record(ctx, first, 1<<20)
	if err != nil {
		return nil, err
	}
	if len(head) < 16 || string(head[:4]) != "HUFF" {
		return nil, invalid
	}
	prefix, rangeTable := int(binary.BigEndian.Uint32(head[8:])), int(binary.BigEndian.Uint32(head[12:]))
	if prefix < 16 || rangeTable < 16 || prefix+256*4 > len(head) || rangeTable+32*8 > len(head) {
		return nil, invalid
	}
	d := &dictionary{}
	for i := range d.prefix {
		d.prefix[i] = binary.BigEndian.Uint32(head[prefix+i*4:])
	}
	for i := 1; i <= 32; i++ {
		table := head[rangeTable+(i-1)*8:]
		d.min[i], d.max[i] = binary.BigEndian.Uint32(table), binary.BigEndian.Uint32(table[4:])
	}
	var total int
	var packed int64
	for index := first + 1; index < first+count; index++ {
		data, err := p.record(ctx, index, 1<<20)
		if err != nil {
			return nil, err
		}
		packed += int64(len(data))
		if packed > 32<<20 {
			return nil, fmt.Errorf("%w: словарь MOBI", format.ErrLimit)
		}
		if len(data) < 16 || string(data[:4]) != "CDIC" {
			return nil, invalid
		}
		start := int(binary.BigEndian.Uint32(data[4:]))
		entries, width := int(binary.BigEndian.Uint32(data[8:])), binary.BigEndian.Uint32(data[12:])
		if start < 16 || start > len(data) || width > 16 || entries > 1<<16 || entries < len(d.phrases) {
			return nil, invalid
		}
		if index == first+1 {
			total = entries
		} else if entries != total {
			return nil, invalid
		}
		record := data[start:]
		length := min(1<<width, total-len(d.phrases))
		if length*2 > len(record) {
			return nil, invalid
		}
		for i := range length {
			position := int(binary.BigEndian.Uint16(record[i*2:]))
			if position < length*2 || position+2 > len(record) {
				return nil, invalid
			}
			size := binary.BigEndian.Uint16(record[position:])
			end := position + 2 + int(size&0x7fff)
			if end > len(record) {
				return nil, invalid
			}
			d.phrases = append(d.phrases, phrase{data: record[position+2 : end], raw: size&0x8000 != 0})
		}
	}
	if total == 0 || len(d.phrases) != total {
		return nil, invalid
	}
	return d, nil
}

func (d *dictionary) decode(ctx context.Context, data []byte, limit int, depth int) ([]byte, error) {
	if depth >= 32 {
		return nil, invalid
	}
	out := make([]byte, 0, min(len(data), limit))
	for bit := 0; bit < len(data)*8; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := bit / 8
		var window uint64
		for i := range 5 {
			window <<= 8
			if start+i < len(data) {
				window |= uint64(data[start+i])
			}
		}
		code := uint32(window >> (8 - bit%8))
		entry := d.prefix[code>>24]
		length, maximum := int(entry&31), entry>>8
		if length == 0 {
			return nil, invalid
		}
		if entry&0x80 == 0 {
			for length < 32 && code>>(32-length) < d.min[length] {
				length++
			}
			maximum = d.max[length]
		}
		bit += length
		if bit > len(data)*8 {
			break
		}
		value := code >> (32 - length)
		if value > maximum || uint64(maximum-value) >= uint64(len(d.phrases)) {
			return nil, invalid
		}
		p := &d.phrases[maximum-value]
		if !p.raw {
			decoded, err := d.decode(ctx, p.data, min(limit-len(out), (32<<20)-d.cached), depth+1)
			if err != nil {
				return nil, err
			}
			if d.cached+len(decoded) > 32<<20 {
				return nil, fmt.Errorf("%w: распакованный словарь MOBI", format.ErrLimit)
			}
			p.data, p.raw = decoded, true
			d.cached += len(decoded)
		}
		if len(p.data) > limit-len(out) {
			return nil, fmt.Errorf("%w: запись HUFF/CDIC", format.ErrLimit)
		}
		out = append(out, p.data...)
	}
	return out, nil
}
