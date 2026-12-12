#!/usr/bin/env python3
import argparse
import hashlib
import io
import json
import os
import shutil
import struct
import subprocess
import sys
import tempfile
import urllib.request
import wave
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


REPO = Path(__file__).resolve().parents[1]
MAT = "https://huggingface.co/matreek/mat-tts-v1/resolve/6bfc8ae1ae29789fd635fb31f4409809029a398a/"
SILERO = "https://models.silero.ai/models/tts/ru/v5_6_ru.pt"
PACKS = {
    "mat": {
        "README.md": (MAT + "README.md", "08903e5f1eea4c4fac39ddd9ef9ee0f27e3a9c5f373e0cc7086b2c1de95caeab"),
        "inference_onnx.py": (MAT + "inference_onnx.py", "2a718a68bcf04feafcbb9737da714d065c9eeb29a7c71653ae749c259d4d0194"),
        "onnx/encoder_int8.onnx": (MAT + "onnx/encoder_int8.onnx", "4e569fce62a72f4d46eb02380dc772d2ad20994b1937a8a5b1523bc872f1ebf5"),
        "onnx/flow_int8.onnx": (MAT + "onnx/flow_int8.onnx", "dee2b4a5602f406175774f6513983967b7a96917f5dc980788fb3b91636ab765"),
        "onnx/vocos.onnx": (MAT + "onnx/vocos.onnx", "879b90f2e521656f0ed64cf53ada757f19c7164ad420bb527f650e5d3cbbddc6"),
        "onnx/voice.json": (MAT + "onnx/voice.json", "1b58a21c579b7bb4f9e7f07abc8c503d0f8f4c453fd22490213aa15ea90d3851"),
        "onnx/stress.tsv": (MAT + "onnx/stress.tsv", "54656d88491aa1016910505aaff9a3f8b9f4bc3eab4d5dda6e3d260b4d7e23af"),
    },
    "silero": {
        "v5_6_ru.pt": (SILERO, "04cc9b1d08ce38bcaa9d02c488d80d3e6806d17f7eaa7c95982f36a3cbf50b2e"),
    },
}
VOICES = {
    "mat": {
        "masha": ("Маша", "female"),
        "masha-happy": ("Маша · радость", "female"),
        "sveta": ("Света", "female"),
        "sveta-poem": ("Света · стихи", "female"),
        "sveta-whisper": ("Света · шёпот", "female"),
        "dima": ("Дима", "male"),
        "dima-angry": ("Дима · гнев", "male"),
        "ruslan": ("Руслан", "male"),
    },
    "silero": {
        "baya": ("Бая", "female"),
        "aidar": ("Айдар", "male"),
        "kseniya": ("Ксения", "female"),
        "xenia": ("Ксения (Xenia)", "female"),
        "eugene": ("Евгений", "male"),
    },
}
REQUIREMENTS = {
    "numpy": "numpy>=1.26,<3",
    "onnxruntime": "onnxruntime>=1.22,<2",
    "soundfile": "soundfile>=0.13,<1",
    "torch": "torch>=2.6,<3",
}


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def download(path, url, checksum):
    if path.is_file() and digest(path) == checksum:
        return
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as staged:
        draft = Path(staged.name)
    try:
        with urllib.request.urlopen(url, timeout=120) as response, draft.open("wb") as output:
            shutil.copyfileobj(response, output)
        if digest(draft) != checksum:
            raise OSError(f"Контрольная сумма файла {path.name} не совпала")
        draft.replace(path)
    finally:
        draft.unlink(missing_ok=True)


def runtime(root, selected):
    environment = root / "runtime"
    python = environment / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
    if not python.is_file():
        subprocess.run([sys.executable, "-m", "venv", str(environment)], check=True)
    packages = ["numpy"]
    if "mat" in selected:
        packages.extend(("onnxruntime", "soundfile"))
    if "silero" in selected:
        packages.append("torch")
    check = subprocess.run([python, "-I", "-c", f"import {', '.join(packages)}"], capture_output=True)
    if check.returncode:
        subprocess.run([python, "-m", "ensurepip"], check=True)
        subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check",
                        *(REQUIREMENTS[name] for name in packages)], check=True)
    return python


def activate(python, root, profile, mode):
    args = ["-I", "-B", str(REPO / "scripts/narration-provider.py"), str(REPO / "narration" / f"{mode}.py"),
            str(root), mode]
    voices = VOICES[mode]
    request = {"voice": f"{mode}:{next(iter(voices))}", "text": "Как тихо море засыпает после дождя.", "language": "ru"}
    probe = subprocess.run([python, *args], input=(json.dumps(request) + "\n").encode(), capture_output=True,
                           check=True, timeout=90, env={**os.environ, "HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1"})
    data = probe.stdout
    if len(data) < 48 or struct.unpack(">I", data[:4])[0] != len(data) - 4:
        raise RuntimeError(f"{mode}: локальная проверка не вернула звук: {probe.stderr.decode(errors='replace')}")
    with wave.open(io.BytesIO(data[4:]), "rb") as sample:
        if sample.getnframes() < sample.getframerate():
            raise RuntimeError(f"{mode}: тестовый звук оказался короче секунды")
    manifest = {"command": str(python), "args": args,
                "voices": [{"id": voice, "label": label, "language": "ru", "gender": gender}
                           for voice, (label, gender) in voices.items()]}
    destination = profile / "narration" / "providers"
    destination.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=destination, delete=False) as staged:
        draft = Path(staged.name)
        json.dump(manifest, staged, ensure_ascii=False, indent=2)
        staged.write("\n")
    try:
        draft.replace(destination / f"{mode}.json")
    finally:
        draft.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description="Локальная установка некоммерческих голосов Mat-TTS и Silero")
    parser.add_argument("assets", type=Path, help="Каталог моделей и среды Python на локальном диске")
    parser.add_argument("--profile", type=Path, required=True, help="Каталог профиля LibreShelf")
    parser.add_argument("--model", action="append", choices=PACKS, help="Модель для установки. По умолчанию обе")
    args = parser.parse_args()
    root, profile = args.assets.resolve(), args.profile.resolve()
    selected = list(dict.fromkeys(args.model or PACKS))
    assets = [(root / mode / name, *file) for mode in selected for name, file in PACKS[mode].items()]
    with ThreadPoolExecutor(max_workers=4) as tasks:
        list(tasks.map(lambda asset: download(*asset), assets))
    python = runtime(root, selected)
    for mode in selected:
        activate(python, root, profile, mode)
        print(f"Локальный синтез {mode} установлен и проверен")


if __name__ == "__main__":
    main()
