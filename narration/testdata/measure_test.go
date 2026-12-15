package main

import (
	"encoding/binary"
	"slices"
	"testing"
)

func TestMeasurePCMFindsOnsetAndIgnoresSilenceOutsideSpeech(t *testing.T) {
	const windowBytes = 960
	pcm := make([]byte, 45*windowBytes)
	signal := int16(-460)
	for _, window := range []int{2, 4, 21} {
		for offset := window * windowBytes; offset < (window+1)*windowBytes; offset += 2 {
			binary.LittleEndian.PutUint16(pcm[offset:], uint16(signal))
		}
	}
	onset, pauses := measurePCM(pcm)
	if onset != 20 || !slices.Equal(pauses, []int{160}) {
		t.Fatalf("сигнал с %d мс, паузы %v", onset, pauses)
	}
	onset, pauses = measurePCM(make([]byte, 20*windowBytes))
	if onset != -1 || len(pauses) != 0 {
		t.Fatalf("для тишины получен сигнал с %d мс, паузы %v", onset, pauses)
	}
}
