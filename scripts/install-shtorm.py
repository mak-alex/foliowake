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
import sysconfig
import tempfile
import urllib.request
import venv
import wave
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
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

# Размеры закреплённых файлов соответствуют Android-пакетам и карточкам модели.
ASSET_SIZES = {
    "config.json": 1159,
    "tokenizer.json": 405108,
    "default-voice.safetensors": 512120,
    "model.q8.gguf": 216252128,
    "README.md": 4376,
    "accents.json.gz": 20954156,
    "yo_words.json.gz": 548914,
    "omographs.json.gz": 219047,
}


def sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def download(url, target, checksum, progress=None):
    staging = target.with_name("." + target.name + ".partial")
    staging.unlink(missing_ok=True)
    if target.is_file() and sha256(target) == checksum:
        return
    target.parent.mkdir(parents=True, exist_ok=True)
    try:
        with urllib.request.urlopen(url, timeout=90) as source, staging.open("xb") as output:
            if progress is None:
                shutil.copyfileobj(source, output)
            else:
                total = int(source.headers.get("Content-Length", "0"))
                received = 0
                progress("download", received, total, target.name)
                for chunk in iter(lambda: source.read(1024 * 1024), b""):
                    output.write(chunk)
                    received += len(chunk)
                    progress("download", received, total, target.name)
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


class InsufficientSpace(OSError):
    pass


def check_space(assets, pending, progress=None):
    required = sum(ASSET_SIZES[target.name] for _, target, _ in pending)
    available = shutil.disk_usage(assets).free
    if progress:
        progress("space", available, required)
    if available < required:
        raise InsufficientSpace(f"Нужно {required} байт, свободно {available} байт")


class InstallBusy(BlockingIOError):
    pass


@contextmanager
def installation_lock(assets):
    with (assets / ".shtorm-install.lock").open("a+b") as lock:
        if os.name == "nt":
            import msvcrt
            if not lock.tell():
                lock.write(b"\0")
                lock.flush()
            lock.seek(0)
            try:
                msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
            except OSError as error:
                raise InstallBusy("Установка Shtorm уже выполняется") from error
        else:
            import fcntl
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError as error:
                raise InstallBusy("Установка Shtorm уже выполняется") from error
        yield


def runtime_requirements(python_version, platform):
    if python_version < (3, 10):
        numpy_version = "2.0.2"
    elif python_version >= (3, 14):
        numpy_version = "2.5.5"
    elif platform == "win-arm64" and python_version >= (3, 11):
        numpy_version = "2.3.5"
    else:
        # Эта версия сохраняет поддержку glibc 2.17 на NAS.
        numpy_version = "2.2.6"
    return {"ptts": "0.8.4", "num2words": "0.5.14", "numpy": numpy_version, "docopt": "0.6.2"}


def install_runtime(assets):
    relative = "Scripts/python.exe" if os.name == "nt" else "bin/python"
    python_version = sys.version_info[:2]
    requirements = runtime_requirements(python_version, sysconfig.get_platform())
    versions = ("import ptts, num2words, numpy; from importlib.metadata import version; "
                f"assert all(version(name) == expected for name, expected in {requirements!r}.items())")
    runtime = "shtorm-runtime-ptts-0.8.4-num2words-0.5.14"
    symlinks = os.name != "nt"
    directories = ["shtorm-runtime", runtime]
    if symlinks:
        directories.append(runtime + "-links")
    # Отдельная среда не меняет уже опубликованные манифесты голосов.
    pinned = f"{runtime}-numpy-{requirements['numpy']}-docopt-0.6.2-py{python_version[0]}.{python_version[1]}"
    pinned += "-links" if symlinks else ""
    directories.append(pinned)
    directories.extend(path.name for path in sorted(assets.glob(pinned + "-*")))
    for directory in directories:
        python = assets / directory / relative
        if not python.is_file():
            continue
        try:
            if not subprocess.run([python, "-I", "-c", versions], capture_output=True).returncode:
                return python
        except OSError:
            continue
    path = assets / pinned
    if path.exists() or path.is_symlink():
        # Не переустанавливать зависимости среды, на которую может ссылаться голос.
        path = Path(tempfile.mkdtemp(prefix=pinned + "-", dir=assets))
    python = path / relative
    try:
        venv.EnvBuilder(symlinks=symlinks, with_pip=False).create(path)
        subprocess.run([python, "-Im", "ensurepip", "--upgrade", "--default-pip"], check=True, stdout=sys.stderr)
        subprocess.run([python, "-m", "pip", "install", "--disable-pip-version-check", "--force-reinstall",
                        *(f"{name}=={version}" for name, version in requirements.items())], check=True, stdout=sys.stderr)
    except Exception:
        shutil.rmtree(path, ignore_errors=True)
        raise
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
    parser.add_argument("--model", choices=MODELS, help="Одна модель. По умолчанию устанавливаются обе.")
    parser.add_argument("--progress-json", action="store_true", help=argparse.SUPPRESS)
    args = parser.parse_args()
    if sys.version_info < (3, 9):
        parser.error("Требуется Python 3.9 или новее")
    assets = args.assets.resolve()
    providers = args.profile.resolve() / "narration" / "providers"
    assets.mkdir(mode=0o700, parents=True, exist_ok=True)
    modes = [args.model] if args.model else list(MODELS)
    progress = (lambda phase, processed, total, filename="": print(json.dumps({
        "phase": phase, "processed": processed, "total": total, "filename": filename,
    }), flush=True)) if args.progress_json else None
    try:
        with installation_lock(assets):
            install(assets, providers, modes, progress)
    except InstallBusy:
        print("Установка Shtorm уже выполняется", file=sys.stderr)
        raise SystemExit(75)
    except InsufficientSpace as error:
        print(error, file=sys.stderr)
        raise SystemExit(76)


def install(assets, providers, modes, progress=None):
    downloads = [(DICTIONARY + name, assets / "ruaccent" / name, checksum)
                 for name, checksum in DICTIONARY_FILES.items()]
    for mode in modes:
        revision, weights, voice, card = MODELS[mode]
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
    pending = []
    for url, target, checksum in downloads:
        target.with_name("." + target.name + ".partial").unlink(missing_ok=True)
        if not target.is_file() or sha256(target) != checksum:
            pending.append((url, target, checksum))
    check_space(assets, pending, progress)
    if progress:
        progress("runtime", 0, 0)
    python = install_runtime(assets)
    # Python-зависимости могут занять часть свободного места.
    check_space(assets, pending, progress)
    if progress:
        for arguments in pending:
            download(*arguments, progress=progress)
    else:
        with ThreadPoolExecutor(max_workers=4) as workers:
            list(workers.map(lambda arguments: download(*arguments), pending))
    runner_source = Path(__file__).resolve().parents[1] / "narration" / "shtorm.py"
    runner = assets / f"shtorm-{sha256(runner_source)[:12]}.py"
    publish_file(runner, runner_source.read_bytes())
    for mode in modes:
        if progress:
            progress("verify", 0, 0)
        model_id = f"shtorm-{mode}-q8"
        command_args = ["-I", str(runner), str(assets / model_id), str(assets / "ruaccent"), model_id]
        verify(python, command_args, model_id)
        manifest = {"command": str(python), "args": command_args,
                    "voices": [{"id": "default", "label": "Диктор", "language": "ru"}]}
        providers.mkdir(mode=0o700, parents=True, exist_ok=True)
        publish_file(providers / (model_id + ".json"), (json.dumps(manifest, ensure_ascii=False) + "\n").encode())
        if progress:
            progress("done", 1, 1)
        else:
            print(f"Установлен и проверен {model_id}", flush=True)


if __name__ == "__main__":
    main()
