package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/pion/opus"
	"github.com/pion/opus/pkg/oggreader"
)

var errNativeOpus = errors.New("не удалось распаковать звуковой фрагмент Opus")

func nativeOpusWAV(ctx context.Context, input io.Reader) ([]byte, error) {
	const sampleRate = 48000
	const headerSize = 44
	limited := &io.LimitedReader{R: input, N: nativeAudioLimit + 1}
	stream, head, err := oggreader.NewWith(limited)
	if err != nil || head.Channels != 1 || head.ChannelMap != 0 || head.Version > 15 {
		return nil, errNativeOpus
	}
	tags, _, err := stream.ParseNextPacket()
	if err != nil || !bytes.HasPrefix(tags, []byte("OpusTags")) {
		return nil, errNativeOpus
	}
	decoder, err := opus.NewDecoderWithOutput(sampleRate, 1)
	if err != nil {
		return nil, errNativeOpus
	}
	frame := make([]int16, sampleRate*120/1000)
	start := int(head.PreSkip)
	gain := math.Pow(10, float64(int16(head.OutputGain))/(20*256))
	var granule uint64
	wave := make([]byte, headerSize)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		packet, page, err := stream.ParseNextPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || len(packet) == 0 || len(packet) > 64<<10 {
			return nil, errNativeOpus
		}
		count, err := decoder.DecodeToInt16(packet, frame)
		if err != nil || count <= 0 || count > len(frame) {
			return nil, errNativeOpus
		}
		granule = page.GranulePosition
		skip := min(start, count)
		start -= skip
		if len(wave)+2*(count-skip) > nativeAudioLimit {
			return nil, errNativeOpus
		}
		for _, sample := range frame[skip:count] {
			if gain != 1 {
				sample = int16(max(-32768, min(32767, math.Round(float64(sample)*gain))))
			}
			wave = binary.LittleEndian.AppendUint16(wave, uint16(sample))
		}
	}
	// Конечная гранула включает задержку кодека, а декодер добавляет хвост последнего кадра.
	if limited.N == 0 || start != 0 || granule <= uint64(head.PreSkip) ||
		granule-uint64(head.PreSkip) > uint64((len(wave)-headerSize)/2) {
		return nil, errNativeOpus
	}
	wave = wave[:headerSize+2*int(granule-uint64(head.PreSkip))]
	if bytes.Count(wave[headerSize:], []byte{0}) == len(wave)-headerSize {
		return nil, errNativeOpus
	}
	copy(wave, "RIFF")
	binary.LittleEndian.PutUint32(wave[4:], uint32(len(wave)-8))
	copy(wave[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wave[16:], 16)
	binary.LittleEndian.PutUint16(wave[20:], 1)
	binary.LittleEndian.PutUint16(wave[22:], 1)
	binary.LittleEndian.PutUint32(wave[24:], sampleRate)
	binary.LittleEndian.PutUint32(wave[28:], sampleRate*2)
	binary.LittleEndian.PutUint16(wave[32:], 2)
	binary.LittleEndian.PutUint16(wave[34:], 16)
	copy(wave[36:], "data")
	binary.LittleEndian.PutUint32(wave[40:], uint32(len(wave)-headerSize))
	return wave, nil
}
