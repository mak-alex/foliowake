import json
import re
import selectors
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request
import zipfile
from pathlib import Path


def request(origin, path, data=None):
    body = json.dumps(data).encode() if data is not None else None
    request = urllib.request.Request(origin + "/api/v1" + path, data=body, headers={
        "Content-Type": "application/json", "X-LibreShelf-Client": "process-e2e",
    })
    with urllib.request.urlopen(request, timeout=4) as response:
        return json.load(response)


def make_index(root, count):
    index = root / "collection.inpx"
    with zipfile.ZipFile(index, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        archive.writestr("structure.info", "TITLE;FILE;EXT;DEL;LANG;LIBID;FOLDER;")
        archive.writestr("books.inp", "".join(
            f"Книга {i:05d}\x04{i}\x04txt\x040\x04ru\x04{i}\x04books.zip\x04\n"
            for i in range(count)
        ))
    with zipfile.ZipFile(root / "books.zip", "w") as archive:
        archive.writestr("0.txt", "Первая сохранённая книга\n\nЕё можно открыть после перезапуска.")
    return index


def wait_for_checkpoint(db_path, count):
    with sqlite3.connect(f"{db_path.as_uri()}?mode=ro", uri=True, timeout=5) as db:
        for _ in range(300):
            row = db.execute("SELECT value FROM catalog_meta WHERE key='scan-cursor:resume'").fetchone()
            if row:
                checkpoint = json.loads(row[0])
                processed = checkpoint["cursor"]["entries"]
                assert 0 < processed < count, f"Сканирование уже завершено: {processed}"
                return checkpoint
            time.sleep(0.01)
    raise AssertionError("Первая порция индекса не сохранена")


def serve_until_partial(binary, data, index, count):
    server = subprocess.Popen([binary, "serve", "--data", str(data), "--addr", "127.0.0.1:0"],
                              stdout=subprocess.PIPE, text=True)
    try:
        with selectors.DefaultSelector() as watched:
            watched.register(server.stdout, selectors.EVENT_READ)
            assert watched.select(10), "Сервер не сообщил адрес"
            address = re.search(r"http://127\.0\.0\.1:\d+", server.stdout.readline())
        assert address, "Адрес сервера отсутствует в выводе CLI"
        origin = address.group(0)
        request(origin, "/sources", {"id": "resume", "kind": "inpx", "path": str(index), "enabled": True})
        request(origin, "/sources/resume/scan", {})
        return wait_for_checkpoint(data / "catalog.sqlite", count)
    finally:
        if server.poll() is None:
            server.kill()
        server.wait(timeout=10)
        server.stdout.close()


def test_restart(binary):
    count = 20000
    with tempfile.TemporaryDirectory(prefix="libreshelf-restart-") as scratch:
        root = Path(scratch)
        data = root / "profile"
        index = make_index(root, count)
        checkpoint = serve_until_partial(binary, data, index, count)
        resumed = subprocess.run([binary, "scan", "--data", str(data), "--id", "resume"],
                                 check=True, capture_output=True, text=True, timeout=90)
        assert json.loads(resumed.stdout)["state"] == "completed", resumed.stdout
        subprocess.run([binary, "verify", "--data", str(data)], check=True, timeout=15)
        with sqlite3.connect(f"{(data / 'catalog.sqlite').as_uri()}?mode=ro", uri=True) as db:
            generation = db.execute("SELECT generation,completed FROM source_runs WHERE source_id='resume'").fetchone()
            books = db.execute("SELECT count(*),sum(index_present) FROM books WHERE source_id='resume'").fetchone()
            assert generation == (checkpoint["generation"], 1), generation
            assert books == (count, count), books
        print(f"Возобновлён INPX после принудительной остановки: {checkpoint['cursor']['entries']} → {count}")


if __name__ == "__main__":
    assert len(sys.argv) == 2, "Укажите путь к собранному libreshelf"
    test_restart(str(Path(sys.argv[1]).resolve()))
