#ifndef LIBRESHELF_PHONON_H
#define LIBRESHELF_PHONON_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

/* Декларации интерфейса Phonon 0.8.4, используемые мостом Go. */
typedef struct PttsHandle PttsHandle;
typedef struct {
    uint32_t frames;
    size_t samples;
    double ttfa_ms;
    double total_ms;
} PttsResult;
typedef bool (*PttsFrameFn)(const float *, size_t, void *);

PttsHandle *ptts_new(const char *dir, uint32_t unit, const char *lang);
bool ptts_speak(PttsHandle *handle, const char *text, PttsFrameFn callback, void *user, PttsResult *out);
bool ptts_set_voice(PttsHandle *handle, const char *name);
const char *ptts_last_error(const PttsHandle *handle);
void ptts_free(PttsHandle *handle);

bool libreshelfSpeak(PttsHandle *handle, const char *text, uintptr_t token);

#endif
