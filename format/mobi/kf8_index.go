package mobi

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math/bits"
	"strings"

	"libreshelf/format"
)

const noIndex = ^uint32(0)

type indexRow struct {
	name string
	tags map[byte][]int
}

type indexField struct {
	tag, mask byte
	control   int
	values    int
}

var kf8Invalid = fmt.Errorf("%w: индекс или разметка Kindle KF8", format.ErrMalformed)

func (p *publication) index(ctx context.Context, relative uint32, limit int, wanted string, labels bool) ([]indexRow, map[int]string, error) {
	available := len(p.offsets) - 1 - p.start
	if relative >= uint32(available) || relative <= uint32(p.recordCount) {
		return nil, nil, kf8Invalid
	}
	start := p.start + int(relative)
	header, err := p.record(ctx, start, 1<<20)
	if err != nil {
		return nil, nil, err
	}
	if len(header) < 56 || string(header[:4]) != "INDX" {
		return nil, nil, kf8Invalid
	}
	read := binary.BigEndian.Uint32
	length, records, total, labelRecords := int(read(header[4:])), int(read(header[24:])), int(read(header[36:])), int(read(header[52:]))
	if length < 56 || length > len(header)-12 || records < 1 || labelRecords < 0 || records >= available-int(relative) || labelRecords >= available-int(relative)-records {
		return nil, nil, kf8Invalid
	}
	if total < 0 || total > limit || labelRecords > 128 {
		return nil, nil, fmt.Errorf("%w: записи индекса KF8", format.ErrLimit)
	}
	fields, controls, err := indexFields(header[length:])
	if err != nil {
		return nil, nil, err
	}
	rows := make([]indexRow, 0, total)
	for i := start + 1; i <= start+records; i++ {
		data, err := p.record(ctx, i, 1<<20)
		if err != nil {
			return nil, nil, err
		}
		if len(data) < 28 || string(data[:4]) != "INDX" {
			return nil, nil, kf8Invalid
		}
		entryStart, idxt, count := int(read(data[4:])), int(read(data[20:])), int(read(data[24:]))
		if entryStart < 28 || idxt < entryStart || idxt > len(data)-4 || count < 0 || count > (len(data)-idxt-4)/2 || string(data[idxt:idxt+4]) != "IDXT" || count > total-len(rows) {
			return nil, nil, kf8Invalid
		}
		offsets := data[idxt+4:]
		for j := range count {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			first, last := int(binary.BigEndian.Uint16(offsets[j*2:])), idxt
			if j+1 < count {
				last = int(binary.BigEndian.Uint16(offsets[(j+1)*2:]))
			}
			if first < entryStart || last <= first || last > idxt {
				return nil, nil, kf8Invalid
			}
			row, err := readIndexRow(data[first:last], fields, controls, wanted)
			if err != nil {
				return nil, nil, err
			}
			rows = append(rows, row)
		}
	}
	if len(rows) != total {
		return nil, nil, kf8Invalid
	}
	if !labels {
		return rows, nil, nil
	}
	names := make(map[int]string)
	for i := range labelRecords {
		data, err := p.record(ctx, start+records+i+1, 1<<16)
		if err != nil {
			return nil, nil, err
		}
		for pos := 0; pos < len(data); {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			remaining := data[pos:]
			if len(remaining) <= 3 && len(bytes.Trim(remaining, "\x00")) == 0 {
				break
			}
			length, width := indexInteger(remaining)
			if width == 0 || length > len(remaining)-width {
				return nil, nil, kf8Invalid
			}
			if length > 0 {
				if len(names) >= maxKF8Entries {
					return nil, nil, fmt.Errorf("%w: подписи оглавления KF8", format.ErrLimit)
				}
				names[(i<<16)+pos] = p.field(remaining[width : width+length])
			}
			pos += width + length
		}
	}
	return rows, names, nil
}

func indexFields(data []byte) ([]indexField, int, error) {
	length, controls := int(binary.BigEndian.Uint32(data[4:])), int(binary.BigEndian.Uint32(data[8:]))
	if string(data[:4]) != "TAGX" || length < 12 || length > len(data) || length%4 != 0 || length > 12+256*4 || controls < 1 || controls > 32 {
		return nil, 0, kf8Invalid
	}
	fields := make([]indexField, 0, (length-12)/4)
	control := 0
	for pos := 12; pos < length; pos += 4 {
		tag, values, mask, end := data[pos], int(data[pos+1]), data[pos+2], data[pos+3]
		if end&1 != 0 {
			control++
			continue
		}
		if control >= controls || values == 0 || mask == 0 {
			return nil, 0, kf8Invalid
		}
		fields = append(fields, indexField{tag: tag, mask: mask, values: values, control: control})
	}
	if control != controls {
		return nil, 0, kf8Invalid
	}
	return fields, controls, nil
}

func readIndexRow(data []byte, fields []indexField, controls int, wanted string) (indexRow, error) {
	end := int(data[0]) + 1
	if len(data)-end < controls {
		return indexRow{}, kf8Invalid
	}
	row := indexRow{name: string(data[1:end]), tags: make(map[byte][]int)}
	controlBytes, values := data[end:end+controls], data[end+controls:]
	byteCounts := make([]int, len(fields))
	for i, field := range fields {
		if controlBytes[field.control]&field.mask == field.mask && bits.OnesCount8(field.mask) > 1 {
			length, width := indexInteger(values)
			if width == 0 {
				return indexRow{}, kf8Invalid
			}
			byteCounts[i] = length
			values = values[width:]
		} else {
			byteCounts[i] = -1
		}
	}
	for i, field := range fields {
		payload := values
		length := byteCounts[i]
		count := int(controlBytes[field.control]&field.mask) >> bits.TrailingZeros8(field.mask)
		count *= field.values
		if length >= 0 {
			if length > len(payload) {
				return indexRow{}, kf8Invalid
			}
			payload, count = payload[:length], length
		}
		for j := 0; j < count; j++ {
			number, width := indexInteger(payload)
			if width == 0 {
				// Некоторые генераторы объявляют повтор пары координат, но записывают её один раз.
				if length < 0 && field.tag == 6 && field.values == 2 && j == 2 && count == 4 &&
					len(payload) <= 3 && len(bytes.Trim(payload, "\x00")) == 0 {
					values = nil
					break
				}
				return indexRow{}, kf8Invalid
			}
			if strings.IndexByte(wanted, field.tag) >= 0 && len(row.tags[field.tag]) < 2 {
				row.tags[field.tag] = append(row.tags[field.tag], number)
			}
			payload, values = payload[width:], values[width:]
			if length >= 0 && len(payload) == 0 {
				break
			}
		}
	}
	return row, nil
}

func indexInteger(data []byte) (int, int) {
	var value uint64
	for i, digit := range data[:min(5, len(data))] {
		value = value<<7 | uint64(digit&127)
		if digit&128 != 0 {
			if value > uint64(^uint(0)>>1) {
				break
			}
			return int(value), i + 1
		}
	}
	return 0, 0
}
