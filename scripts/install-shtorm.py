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
import venv
import wave
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path


MODELS = {
    "slow": ("2b7abadf0413eaf49d908bfa5c081c921efac30a",
             "f94de90cf287ba30e4735d25295f4ec6f8580b74e961087b00b07d9fda520ed5",
             "b3d3c78f42785bae7af21e11738acba34bf0f2327790a94a38f98f9e80daa117",
             "c665680e5c2ee7264b542d9cbf73f8f037076c46ec76f4bce8503ab896bc4035"),
    "fast": ("2369d8ca3d80b56e9e4a2c37f4efb44b4bf89e9c",
             "f10a1a33e88109472221ce01862fa001bfd55069d15dbfd237f994dea4796072",
             "5161cfe6bb24082902651de53761c66f48f4c1ba942aa734125a73a26743f967",
             "c16e3496223b9ecdfb69f7e0a077046c5aaa2df9a8f67a531ecc1097be5efa1f"),
}
DICTIONARY = "https://huggingface.co/ruaccent/accentuator/resolve/b78ae5ea1e62beaf138bed1865cd8c3b0b5ca855/dictionary/"
DICTIONARY_FILES = {
    "accents.json.gz": "aa460ebba90de00fbbf3d41d121961f605b98667e45efb7920f127473b15515e",
    "yo_words.json.gz": "a19fa89a964a0691d9fe4ee384783e3934904891843d8f59a1c480d67947a82a",
    "omographs.json.gz": "04a9e81c68d65f65ba493fe0110f99e79087548c2beeec3032e2b66e28706f36",
}


def sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def download(url, target, checksum):
    if target.is_file() and sha256(target) == checksum:
        return
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as output:
        staging = Path(output.name)
    try:
        with urllib.request.urlopen(url, timeout=90) as source, staging.open("wb") as output:
            shutil.copyfileobj(source, output)
        if sha256(staging) != checksum:
            raise ValueError(f"Контрольная сумма {target.name} не совпала")
        staging.replace(target)
    finally:
        staging.unlink(missing_ok=True)


def publish_file(target, content):
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as output:
        staging = Path(output.name)
        try:
            output.write(content)
            output.close()
            staging.replace(target)
        finally:
            staging.unlink(missing_ok=True)


def install_runtime(path):
    python = path / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
    versions = "from importlib.metadata import version; assert version('ptts') == '0.8.4' and version('num2words') == '0.5.14'"
    if not python.is_file() or subprocess.run([python, "-I", "-c", versions], capture_output=True).returncode:
        venv.EnvBuilder(with_pip=True).create(path)
        subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check",
                        "ptts==0.8.4", "num2words==0.5.14"], check=True)
    return python


def verify(command, args, model_id):
    request = json.dumps({"voice": model_id + ":default", "language": "ru",
                          "text": "Звонок раздался уже за полночь."}) + "\n"
    response = subprocess.run([command, *args], input=request.encode(), stdout=subprocess.PIPE,
                              check=True, timeout=60,
                              env={**os.environ, "HF_HUB_OFFLINE": "1"}).stdout
    if len(response) <= 4 or struct.unpack(">I", response[:4])[0] != len(response) - 4:
        raise RuntimeError(f"Модель {model_id} не вернула звук")
    with wave.open(io.BytesIO(response[4:])) as audio:
        if audio.getframerate() != 24000 or audio.getnframes() == 0:
            raise RuntimeError(f"Формат звука {model_id} не подтверждён")


def main():
    parser = argparse.ArgumentParser(description="Локальная установка Shtorm Slow и Fast Q8 для LibreShelf")
    parser.add_argument("profile", type=Path, help="Каталог данных LibreShelf")
    parser.add_argument("--assets", required=True, type=Path, help="Локальный каталог для моделей и среды Phonon")
    args = parser.parse_args()
    if sys.version_info < (3, 9):
        parser.error("Требуется Python 3.9 или новее")
    assets = args.assets.resolve()
    providers = args.profile.resolve() / "narration" / "providers"
    assets.mkdir(mode=0o700, parents=True, exist_ok=True)
    python = install_runtime(assets / "shtorm-runtime")
    downloads = [(DICTIONARY + name, assets / "ruaccent" / name, checksum)
                 for name, checksum in DICTIONARY_FILES.items()]
    for mode, (revision, weights, voice, card) in MODELS.items():
        url = f"https://huggingface.co/kvark128/PocketTTS-RU-{mode}-phonon/resolve/{revision}/"
        files = {
            "config.json": "1d18f271f05d9f8093be7b9dcab3810573a56265775e84c57d480f905fb88644",
            "tokenizer.json": "47c5f91ceae4a6a1c411c5ff1a1f03bd50ef9f763f74e9fcd8ab804bb6b1c2cd",
            "model.q8.gguf": weights,
            "default-voice.safetensors": voice,
            "README.md": card,
        }
        downloads.extend((url + name, assets / f"shtorm-{mode}-q8" / name, checksum)
                         for name, checksum in files.items())
    with ThreadPoolExecutor(max_workers=4) as workers:
        list(workers.map(lambda arguments: download(*arguments), downloads))
    runner_source = Path(__file__).resolve().parents[1] / "narration" / "shtorm.py"
    runner = assets / f"shtorm-{sha256(runner_source)[:12]}.py"
    publish_file(runner, runner_source.read_bytes())
    for mode in MODELS:
        model_id = f"shtorm-{mode}-q8"
        command_args = ["-I", str(runner), str(assets / model_id), str(assets / "ruaccent"), model_id]
        verify(python, command_args, model_id)
        manifest = {"command": str(python), "args": command_args,
                    "voices": [{"id": "default", "label": "Диктор", "language": "ru"}]}
        providers.mkdir(mode=0o700, parents=True, exist_ok=True)
        publish_file(providers / (model_id + ".json"), (json.dumps(manifest, ensure_ascii=False) + "\n").encode())
        print(f"Установлен и проверен {model_id}", flush=True)


if __name__ == "__main__":
    main()
