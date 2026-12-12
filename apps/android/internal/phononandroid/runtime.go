//go:build android && arm64 && cgo && libreshelf_phonon

package phononandroid

/*
#cgo LDFLAGS: -L${SRCDIR}/../../.mygo/phonon -l:libptts_ffi.a -ldl -llog -lunwind -ldl -lm -lc
#include <stdlib.h>
#include "phonon.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/cgo"
	"strings"
	"sync/atomic"
	"unsafe"
)

var modelSlot = make(chan struct{}, 1)
var modelDir string
var model *C.PttsHandle
var releasing atomic.Bool

func Supported() bool {
	return true
}

// Release освобождает загруженную модель после завершения текущего синтеза.
func Release() {
	if !releasing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		modelSlot <- struct{}{}
		closeModel()
		releasing.Store(false)
		<-modelSlot
	}()
}

func Synthesize(ctx context.Context, dir string, chunks []string, wavPath string) error {
	if dir == "" || strings.ContainsRune(dir, 0) || len(chunks) == 0 {
		return errors.New("не указаны модель и фрагмент озвучивания")
	}
	select {
	case modelSlot <- struct{}{}:
		defer func() { <-modelSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if modelDir != dir {
		closeModel()
		var err error
		model, err = openModel(dir)
		if err != nil {
			return err
		}
		modelDir = dir
	}
	audio := frameBuffer{ctx: ctx, wave: make(wave, waveHeaderSize, 16<<10)}
	callback := cgo.NewHandle(&audio)
	defer callback.Delete()
	for _, chunk := range chunks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := speak(model, chunk, callback); err != nil {
			return err
		}
		if audio.err != nil {
			return audio.err
		}
	}
	return audio.wave.save(ctx, wavPath)
}

func closeModel() {
	C.ptts_free(model)
	model, modelDir = nil, ""
}

func openModel(dir string) (*C.PttsHandle, error) {
	path, language, voice := C.CString(dir), C.CString("none"), C.CString("default")
	defer C.free(unsafe.Pointer(path))
	defer C.free(unsafe.Pointer(language))
	defer C.free(unsafe.Pointer(voice))
	// Сообщение об ошибке загрузки хранится в локальных данных потока Phonon.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	m := C.ptts_new(path, 0, language)
	if m == nil {
		return nil, fmt.Errorf("не удалось загрузить локальную модель Phonon (%s)", C.GoString(C.ptts_last_error(nil)))
	}
	if !C.ptts_set_voice(m, voice) {
		err := fmt.Errorf("голос «Диктор» недоступен в комплекте модели (%s)", C.GoString(C.ptts_last_error(m)))
		C.ptts_free(m)
		return nil, err
	}
	return m, nil
}

func speak(m *C.PttsHandle, chunk string, callback cgo.Handle) error {
	if len(chunk) == 0 || len(chunk) > 2048 || strings.ContainsRune(chunk, 0) {
		return errors.New("некорректный фрагмент для локального озвучивания")
	}
	text := C.CString(chunk)
	defer C.free(unsafe.Pointer(text))
	if !C.libreshelfSpeak(m, text, C.uintptr_t(callback)) {
		return fmt.Errorf("ошибка локального синтеза Phonon (%s)", C.GoString(C.ptts_last_error(m)))
	}
	return nil
}

type frameBuffer struct {
	ctx  context.Context
	wave wave
	err  error
}

//export libreshelfPttsFrame
func libreshelfPttsFrame(token C.uintptr_t, pcm *C.float, count C.size_t) C.bool {
	buffer := cgo.Handle(token).Value().(*frameBuffer)
	if buffer.err = buffer.ctx.Err(); buffer.err != nil {
		return false
	}
	if count > C.size_t((maxWaveSize-len(buffer.wave))/2) || pcm == nil && count != 0 {
		buffer.err = errInvalidAudio
		return false
	}
	buffer.err = buffer.wave.appendSamples(unsafe.Slice((*float32)(unsafe.Pointer(pcm)), int(count)))
	return C.bool(buffer.err == nil)
}
