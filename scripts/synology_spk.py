#!/usr/bin/env python3
import argparse
import hashlib
import json
import re
import tarfile
from pathlib import Path, PurePosixPath

VERSION = re.compile(r"(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})")
LIFECYCLE_SCRIPTS = (
    "scripts/preinst", "scripts/postinst", "scripts/preupgrade",
    "scripts/postupgrade", "scripts/start-stop-status",
)


def revision(version):
    if not VERSION.fullmatch(version):
        raise ValueError(f"Неверная версия Foliowake для пакета DSM: {version}")
    major, minor, patch = map(int, version.split("."))
    # Начиная с миллиона, номера релизов отделены от номеров пробных пакетов.
    build = 1_000_000 + major * 1_000_000 + minor * 1000 + patch
    if build > 999_999_999:
        raise ValueError("Номер сборки выходит за пределы, поддерживаемые сборщиком SPK.")
    return build


def package_name(version):
    return f"foliowake-{version}-{revision(version)}-dsm7-v1000.spk"


def members(archive):
    entries = {}
    for item in archive:
        path = PurePosixPath(item.name)
        if (path.is_absolute() or ".." in path.parts or path.as_posix() != item.name or item.name in entries
                or not (item.isdir() or item.isfile())):
            raise ValueError(f"Недопустимая запись архива: {item.name}")
        entries[item.name] = item
    return entries


def require_file(entries, name, executable=False):
    item = entries.get(name)
    if item is None or not item.isfile() or item.size == 0 or executable and not item.mode & 0o111:
        raise ValueError(f"Некорректный файл пакета: {name}")
    return item


def validate(version, path, *, require_narration=False):
    if path.name != package_name(version):
        raise ValueError("Имя SPK не соответствует версии выпуска.")
    if not path.is_file() or path.is_symlink():
        raise ValueError("SPK должен быть обычным файлом.")
    with tarfile.open(path, "r:") as outer:
        entries = members(outer)
        for name in LIFECYCLE_SCRIPTS:
            require_file(entries, name, executable=True)
        for name in ("PACKAGE_ICON.PNG", "PACKAGE_ICON_256.PNG"):
            require_file(entries, name)
        with outer.extractfile(require_file(entries, "INFO")) as stream:
            data = stream.read(4097)
        if len(data) > 4096:
            raise ValueError("Поля INFO превышают допустимый размер.")
        info = {}
        for line in data.decode("utf-8").splitlines():
            field = re.fullmatch(r'([a-z_]+)="([^"]*)"', line)
            if field is None or field[1] in info:
                raise ValueError("Некорректные поля INFO.")
            info[field[1]] = field[2]
        if info.get("package") != "Foliowake" or info.get("arch") != "v1000":
            raise ValueError("Идентификатор пакета или архитектура DSM не совпадают.")
        if info.get("version") != f"{version}-{revision(version)}":
            raise ValueError("Версия в INFO не совпадает с выпуском.")
        with outer.extractfile(require_file(entries, "conf/privilege")) as stream:
            privilege = json.loads(stream.read(4097))
        defaults = privilege.get("defaults") if isinstance(privilege, dict) else None
        if not isinstance(defaults, dict) or defaults.get("run-as") != "package":
            raise ValueError("Пакет DSM должен запускаться от отдельного пользователя.")

        with outer.extractfile(require_file(entries, "package.tgz")) as payload:
            checksum = hashlib.file_digest(payload, lambda: hashlib.md5(usedforsecurity=False)).hexdigest()
            if info.get("checksum") != checksum:
                raise ValueError("Контрольная сумма package.tgz не совпадает с INFO.")
            payload.seek(0)
            with tarfile.open(fileobj=payload, mode="r:gz") as inner:
                inner_entries = members(inner)
                program = require_file(inner_entries, "bin/foliowake", executable=True)
                if require_narration:
                    require_file(inner_entries, "scripts/install-shtorm.py")
                    require_file(inner_entries, "narration/shtorm.py")
                with inner.extractfile(program) as binary:
                    header = binary.read(20)
                # ELF64 little-endian и e_machine EM_X86_64.
                if header[:7] != b"\x7fELF\x02\x01\x01" or header[18:20] != b"\x3e\x00":
                    raise ValueError("Сервер внутри SPK не является исполняемым файлом x86-64.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("archive", nargs="?", type=Path)
    parser.add_argument("--require-narration", action="store_true")
    args = parser.parse_args()
    try:
        if args.archive is None:
            print(revision(args.version))
        else:
            validate(args.version, args.archive, require_narration=args.require_narration)
    except (OSError, EOFError, tarfile.TarError, ValueError) as error:
        raise SystemExit(f"Некорректный пакет Synology: {error}")
