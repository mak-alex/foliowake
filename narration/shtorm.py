#!/usr/bin/env python3
import gzip
import io
import json
import re
import struct
import sys
import wave
from pathlib import Path


VOWELS = "аеёиоуыэюя"
LATIN = re.compile(r"[a-zA-Z]+")
NUMBERS = re.compile(r"[0-9]+(?:[.,][0-9]+)?")
RUSSIAN = re.compile(r"[а-яё́]+", re.IGNORECASE)
LATIN_LETTER_NAMES = dict(zip("abcdefghijklmnopqrstuvwxyz",
                             "эй би си ди и эф джи эйч ай джей кей эл эм эн оу пи кью ар эс ти ю ви дабл-ю экс уай зед".split()))
LATIN_LETTERS = str.maketrans(dict(zip("abcdefghijklmnopqrstuvwxyz", "абкдефгхийклмнопкрстуввкыз")))
SPLIT_AT = re.compile(r"[.!?…;:](?:[»”\"])?\s+")


def normalize(text, accents, yo, homographs):
    def latin(match):
        word = match[0]
        if word.isupper():
            return " ".join(LATIN_LETTER_NAMES[letter] for letter in word.lower())
        return re.sub(r"sh|ch|ph|th", lambda m: {"sh": "ш", "ch": "ч", "ph": "ф", "th": "т"}[m[0]],
                      word.lower()).translate(LATIN_LETTERS)

    def number(match):
        from num2words import num2words
        source = match[0]
        if len(source) > 12:
            return " ".join(num2words(int(digit), lang="ru") for digit in source if digit.isdigit())
        return num2words(source.replace(",", "."), lang="ru")

    def mark(match):
        original = match[0]
        if "́" in original:
            return original
        name = original.lower()
        word = name if name in ("все", "всем") or "ё" in name else yo.get(name, name)
        if word in homographs or "ё" in word or sum(letter in VOWELS for letter in word) < 2:
            stressed = word
        else:
            stressed = re.sub(r"\+([" + VOWELS + "])", r"\1́", accents.get(word, word))
        if original.isupper():
            return stressed.upper()
        if original[0].isupper():
            return stressed[0].upper() + stressed[1:]
        return stressed

    return RUSSIAN.sub(mark, NUMBERS.sub(number, LATIN.sub(latin, text)))


def split_text(text):
    result = []
    text = " ".join(text.split())
    while len(text) > 165:
        limit = text[:166]
        stops = list(SPLIT_AT.finditer(limit))
        end = stops[-1].end() if stops and stops[-1].end() >= 60 else limit.rfind(" ")
        if end <= 0:
            end = 165
        if end < len(text) and text[end] == "́":
            end += 1
        result.append(text[:end].rstrip())
        text = text[end:].lstrip()
    if text:
        result.append(text)
    return result


def read_dictionary(path):
    with gzip.open(path, "rt", encoding="utf-8") as source:
        return json.load(source)


def run(model_path, dictionary_path, model_id):
    import numpy as np
    import ptts

    ptts.set_num_threads(2)
    model = ptts.TTS(model=str(model_path), device="cpu", quant="q8", lang=None, voice="default")
    if model.quant != "q8_0" or "default" not in model.voices:
        raise RuntimeError("Ожидается модель Q8 и голос из её комплекта")
    accents = read_dictionary(dictionary_path / "accents.json.gz")
    yo = read_dictionary(dictionary_path / "yo_words.json.gz")
    homographs = read_dictionary(dictionary_path / "omographs.json.gz")
    output = sys.stdout.buffer
    for line in sys.stdin:
        payload = b""
        try:
            request = json.loads(line)
            if request["voice"] != model_id + ":default" or request["language"] != "ru":
                raise ValueError("Голос недоступен")
            text = request["text"]
            if not isinstance(text, str) or not text.strip() or len(text) > 480:
                raise ValueError("Некорректный фрагмент")
            chunks = split_text(normalize(text, accents, yo, homographs))
            waveform = np.concatenate([model.synth(chunk) for chunk in chunks])
            if waveform.size:
                stream = io.BytesIO()
                with wave.open(stream, "wb") as wav:
                    wav.setparams((1, 2, model.sample_rate, 0, "NONE", "not compressed"))
                    wav.writeframes((np.clip(waveform, -1, 1) * 32767).astype("<i2").tobytes())
                payload = stream.getvalue()
        except Exception as error:
            print(f"Ошибка синтеза Phonon ({type(error).__name__})", file=sys.stderr)
        output.write(struct.pack(">I", len(payload)) + payload)
        output.flush()


if __name__ == "__main__":
    run(Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve(), sys.argv[3])
