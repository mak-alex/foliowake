#!/usr/bin/env python3
import argparse
import io
import json
import os
import struct
import subprocess
import tempfile
import wave
from pathlib import Path


VOICES = (
    {"id": "voice_1", "label": "Женский", "language": "ru", "gender": "female"},
    {"id": "voice_2", "label": "Мужской", "language": "ru", "gender": "male"},
)
TEXT = "Звонок раздался уже за полночь. — Ты всё-таки пришёл? — спросила Марина. — Пришёл, — ответил он."


def verify(command, model):
    requests = "".join(json.dumps({"voice": "gigaedge:" + voice["id"], "language": "ru", "text": TEXT}, ensure_ascii=False) + "\n"
                       for voice in VOICES)
    response = subprocess.run([command, model], input=requests.encode(), stdout=subprocess.PIPE,
                              check=True, timeout=60).stdout
    stream = io.BytesIO(response)
    for voice in VOICES:
        header = stream.read(4)
        if len(header) != 4:
            raise ValueError(f"Ответ голоса {voice['id']} не получен")
        size = struct.unpack(">I", header)[0]
        audio = stream.read(size)
        if size < 48000 or len(audio) != size:
            raise ValueError(f"Фонограмма голоса {voice['id']} неполная")
        with wave.open(io.BytesIO(audio)) as wav:
            if (wav.getnchannels(), wav.getsampwidth(), wav.getframerate()) != (1, 2, 24000) or not any(wav.readframes(wav.getnframes())):
                raise ValueError(f"Формат фонограммы голоса {voice['id']} не подтверждён")
    if stream.read(1):
        raise ValueError("Исполняемый файл вернул данные за пределами фонограмм")


def main():
    parser = argparse.ArgumentParser(description="Подключение локальной модели GigaEdge TTS к LibreShelf")
    parser.add_argument("profile", type=Path, help="Каталог данных LibreShelf")
    parser.add_argument("--assets", required=True, type=Path, help="Готовый каталог с бинарником libreShelf-gigaedge и моделью")
    args = parser.parse_args()
    assets = args.assets.resolve()
    command, model = assets / "libreshelf-gigaedge", assets / "model"
    if not command.is_file() or not os.access(command, os.X_OK) or not (model / "config.yaml").is_file() or not (model / "NOTICE").is_file():
        parser.error("каталог должен содержать исполняемый файл libreshelf-gigaedge, model/config.yaml и model/NOTICE")
    verify(command, model)
    providers = args.profile.resolve() / "narration" / "providers"
    providers.mkdir(mode=0o700, parents=True, exist_ok=True)
    manifest = {"command": str(command), "args": [str(model)], "voices": VOICES}
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=providers, delete=False) as output:
        staging = Path(output.name)
        try:
            json.dump(manifest, output, ensure_ascii=False)
            output.write("\n")
            output.close()
            staging.replace(providers / "gigaedge.json")
        finally:
            staging.unlink(missing_ok=True)
    print("Установлены и проверены оба голоса GigaEdge TTS")


if __name__ == "__main__":
    main()
