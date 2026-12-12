//go:build android && arm64 && cgo && libreshelf_phonon

#include "phonon.h"

extern bool libreshelfPttsFrame(uintptr_t token, float *pcm, size_t count);

static bool forward_frame(const float *pcm, size_t count, void *token) {
    return libreshelfPttsFrame((uintptr_t)token, (float *)pcm, count);
}

bool libreshelfSpeak(PttsHandle *handle, const char *text, uintptr_t token) {
    PttsResult result = {0};
    return ptts_speak(handle, text, forward_frame, (void *)token, &result);
}
