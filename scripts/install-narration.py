#!/usr/bin/env python3
import argparse
import os
import shutil
import subprocess
import sys
import tempfile
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


PACKS = {
    "mini": ("8e89ae2a718ee4bb893c67d67657e520e6112faf", "kitten_tts_2_mini.onnx"),
    "nano": ("0843ae614780b04e4260c91b601e374c4b81250d", "kitten_tts_2_nano_ru_int4.onnx"),
}


def download(url, destination):
    if destination.is_file() and destination.stat().st_size > 0:
        return
    with tempfile.NamedTemporaryFile(dir=destination.parent, delete=False) as staging:
        draft = Path(staging.name)
    try:
        with urllib.request.urlopen(url, timeout=60) as reply, draft.open("wb") as output:
            shutil.copyfileobj(reply, output)
            size = int(reply.headers.get("Content-Length") or 0)
            if size and output.tell() != size:
                raise OSError(f"Не удалось полностью загрузить {destination.name}")
        draft.replace(destination)
    finally:
        draft.unlink(missing_ok=True)


def install_model(root, model):
    revision, artifact = PACKS[model]
    base = f"https://huggingface.co/KittenML/kitten-tts-2-{model}/resolve/{revision}/"
    destination = root / model
    destination.mkdir(mode=0o700, exist_ok=True)
    for name in ("README.md", "config.json", "vocab.json", "voices_ru.npz", artifact):
        download(base + name, destination / name)


def install_english(root, python):
    subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check", "torch>=2.6,<3", "transformers>=4.55,<5",
                    "spacy>=3.8,<3.9", "https://github.com/explosion/spacy-models/releases/download/en_core_web_sm-3.8.0/en_core_web_sm-3.8.0-py3-none-any.whl"], check=True)
    revision, _ = PACKS["mini"]
    base = f"https://huggingface.co/KittenML/kitten-tts-2-mini/resolve/{revision}/"
    model_dir = root / "mini"
    for name in ("voices_en.npz", "g2p/cmu_misaki_us.json", "g2p/g2p_bart_en_us/config.json",
                 "g2p/g2p_bart_en_us/generation_config.json", "g2p/g2p_bart_en_us/model.safetensors"):
        destination = model_dir / name
        destination.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        download(base + name, destination)
    move_appledouble(root, python)
    smoke_test = """
import sys
import en_core_web_sm
import torch
from kittenml import KittenTTS2Tiny
torch.set_num_threads(2)
torch.set_num_interop_threads(1)
model = KittenTTS2Tiny(sys.argv[1], threads=2)
if model.generate('The sea whispered against the harbor.', voice='Eleanor', language='en').size < 24000:
    raise RuntimeError('Английская модель не прошла проверку')
"""
    subprocess.run([python, "-I", "-c", smoke_test, str(model_dir)], check=True, timeout=120,
                   env={**os.environ, "HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1", "OMP_NUM_THREADS": "2"})
    (model_dir / "english.ready").write_text(revision + "\n", encoding="utf-8")


def move_appledouble(root, python):
    if sys.platform != "darwin":
        return
    locate = "import importlib.util; print(importlib.util.find_spec('transformers').origin)"
    package = Path(subprocess.check_output([python, "-I", "-c", locate], text=True).strip()).parent
    backup = None
    for path in package.rglob("._*.py"):
        with path.open("rb") as source:
            if source.read(4) != b"\x00\x05\x16\x07":
                continue
        if backup is None:
            backup = Path(tempfile.mkdtemp(prefix=".appledouble-", dir=root / "runtime"))
        destination = backup / path.relative_to(package)
        destination.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        path.rename(destination)


def main():
    parser = argparse.ArgumentParser(description="Установка локального синтеза речи LibreShelf")
    parser.add_argument("directory", type=Path, help="Путь к каталогу narration внутри профиля LibreShelf")
    parser.add_argument("--nano-only", action="store_true", help="Установить компактную модель Nano")
    parser.add_argument("--english", action="store_true", help="Добавить английские голоса Mini")
    args = parser.parse_args()
    if args.nano_only and args.english:
        parser.error("английские голоса требуют модель Mini")
    root = args.directory.resolve()
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    runtime = root / "runtime"
    python = runtime / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
    if not python.exists():
        subprocess.run([sys.executable, "-m", "venv", str(runtime)], check=True)
    subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check", "--no-deps", "kittenml==0.9.9"], check=True)
    subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check", "numpy<3", "onnxruntime>=1.22,<2",
                    "huggingface-hub<2", "espeakng-loader==0.2.4", "phonemizer>=3.4,<4", "misaki==0.9.4", "num2words==0.5.14"], check=True)
    models = ("nano",) if args.nano_only else ("mini", "nano")
    with ThreadPoolExecutor(max_workers=len(models)) as workers:
        list(workers.map(lambda model: install_model(root, model), models))
    if args.english:
        install_english(root, python)
    subprocess.run([python, "-I", "-c", "import onnxruntime; from kittenml import KittenTTS2Tiny"], check=True)
    print(f"Модели озвучивания установлены в {root}")


if __name__ == "__main__":
    main()
