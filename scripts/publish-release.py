#!/usr/bin/env python3
import hashlib
import json
import os
import re
import subprocess
import sys
import time
from pathlib import Path

from synology_spk import package_name

TARGETS = (
    "darwin-arm64", "linux-386", "linux-amd64", "linux-arm64", "linux-armv7",
    "windows-386", "windows-amd64", "windows-arm64",
)


def github(*args):
    return subprocess.check_output(["gh", *args], text=True)


def find_release(repo, tag):
    pages = json.loads(github("api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100"))
    matches = [release for page in pages for release in page if release["tag_name"] == tag]
    if len(matches) > 1:
        raise SystemExit(f"Для {tag} найдено несколько выпусков.")
    return matches[0] if matches else None


def remote_assets(release):
    return {
        asset["name"]: (asset["size"], asset.get("digest"), asset["state"])
        for asset in release["assets"]
    }


def create_draft(repo, tag, title, notes):
    ref = json.loads(github("api", f"repos/{repo}/git/ref/tags/{tag}"))
    if ref.get("ref") != f"refs/tags/{tag}":
        raise SystemExit(f"Удалённый тег {tag} не подтверждён.")
    try:
        release = json.loads(github(
            "api", "--method", "POST", f"repos/{repo}/releases",
            "-f", "tag_name=" + tag, "-f", "name=" + title,
            "-F", "draft=true", "-F", "prerelease=false", "-F", "body=@" + str(notes),
        ))
    except (subprocess.CalledProcessError, json.JSONDecodeError):
        # При потере ответа запрос создания мог уже дойти до GitHub.
        for delay in (0.5, 1, 2):
            time.sleep(delay)
            release = find_release(repo, tag)
            if release is not None:
                return release
        raise
    if release.get("draft") is not True:
        raise SystemExit(f"GitHub не вернул черновик {tag}.")
    return release


def publish(repo, tag, directory, notes):
    version = tag.removeprefix("v")
    names = {f"foliowake-{version}-{target}.zip" for target in TARGETS}
    names.update({f"foliowake-{version}-android.apk", f"foliowake-{version}-android.apk.json", package_name(version), "SHA256SUMS"})
    if {file.name for file in directory.iterdir()} != names or not notes.read_text(encoding="utf-8").strip():
        raise SystemExit("Неполный комплект выпуска или отсутствует описание изменений.")

    expected = {}
    for name in sorted(names):
        file = directory / name
        size = file.stat().st_size
        if not file.is_file() or file.is_symlink() or size == 0:
            raise SystemExit(f"Некорректный файл выпуска: {name}")
        with file.open("rb") as stream:
            expected[name] = (size, "sha256:" + hashlib.file_digest(stream, "sha256").hexdigest(), "uploaded")

    release = find_release(repo, tag)
    title = "Foliowake " + version
    if release is None:
        release = create_draft(repo, tag, title, notes)
    release_id = release.get("id")
    if type(release_id) is not int or release_id <= 0 or release.get("tag_name") != tag or release["prerelease"]:
        raise SystemExit(f"Стабильный черновик {tag} недоступен.")

    current = remote_assets(release)
    if not release["draft"]:
        if current != expected:
            raise SystemExit(f"Опубликованный {tag} отличается от текущей сборки. Выпуск сохранён.")
        print(f"{tag} уже опубликован с теми же файлами.")
        return
    if current.keys() - names:
        raise SystemExit(f"В черновике {tag} есть файлы вне комплекта выпуска.")

    endpoint = f"repos/{repo}/releases/{release_id}"
    asset_ids = {asset["name"]: asset["id"] for asset in release["assets"]}
    for name in expected:
        if current.get(name) == expected[name]:
            continue
        if name in asset_ids:
            github("api", "--method", "DELETE", f"repos/{repo}/releases/assets/{asset_ids[name]}")
        github("api", "--method", "POST", f"https://uploads.github.com/{endpoint}/assets?name={name}",
               "-H", "Content-Type: application/octet-stream", "--input", str(directory / name))

    verified = json.loads(github("api", endpoint))
    if verified["id"] != release_id or verified["tag_name"] != tag or verified["prerelease"] or remote_assets(verified) != expected:
        raise SystemExit(f"Файлы {tag} на GitHub не совпали по именам, размеру или SHA-256.")
    if not verified["draft"]:
        print(f"{tag} уже опубликован с теми же файлами.")
        return

    response = json.loads(github(
        "api", "--method", "PATCH", endpoint, "-F", "draft=false", "-F", "prerelease=false",
        "-f", "name=" + title, "-f", "make_latest=legacy", "-F", "body=@" + str(notes),
    ))
    if response["id"] != release_id or response["draft"] or response["prerelease"] or response["tag_name"] != tag:
        raise SystemExit(f"GitHub не подтвердил публикацию {tag}.")
    print(f"Стабильный выпуск {tag} опубликован.")


if __name__ == "__main__":
    tag = "v" + os.environ["RELEASE_VERSION"]
    if (
        os.environ.get("GITHUB_EVENT_NAME") != "push"
        or os.environ.get("GITHUB_REF") != "refs/tags/" + tag
        or not re.fullmatch(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", tag)
    ):
        raise SystemExit("Публикация возможна только при отправке соответствующего стабильного тега.")
    publish(os.environ["GITHUB_REPOSITORY"], tag, *map(Path, sys.argv[1:]))
