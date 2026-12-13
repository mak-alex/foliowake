import argparse
import hashlib
import json
import os
import re
import subprocess
import tempfile
import time
import xml.etree.ElementTree as ET
from itertools import pairwise
from pathlib import Path
from urllib.request import urlopen
from zipfile import ZIP_DEFLATED, ZipFile


PACKAGE = "org.libreshelf.android"
TITLE = "Foliowake E2E Offline"
MARKERS = ("The first offline page is visible.", "The second offline page is visible.")
UI_DUMP = "/sdcard/foliowake-e2e-window.xml"
FIXTURE = "foliowake-e2e-offline.epub"
SHELF_CONTROL = "Foliowake Shelf Control"
MANUAL_SHELF = "Offline Manual Shelf"
SMART_SHELF = "Offline Smart Shelf"


def make_book(path):
    icon = Path(__file__).resolve().parents[3] / "web/static/touch-icon.png"
    with ZipFile(path, "w") as book:
        book.writestr("mimetype", "application/epub+zip")
        book.writestr("META-INF/container.xml", """<container version="1.0"
 xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles>
 <rootfile full-path="content.opf" media-type="application/oebps-package+xml"/>
 </rootfiles></container>""", ZIP_DEFLATED)
        book.writestr("content.opf", f"""<package xmlns="http://www.idpf.org/2007/opf"
 version="3.0" unique-identifier="id">
 <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
 <dc:identifier id="id">urn:foliowake:android-e2e</dc:identifier>
 <dc:title>{TITLE}</dc:title><dc:language>ru</dc:language>
 <meta property="dcterms:modified">2026-01-01T00:00:00Z</meta></metadata>
 <manifest>
 <item id="cover" href="cover.png" media-type="image/png" properties="cover-image"/>
 <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
 <item id="one" href="one.xhtml" media-type="application/xhtml+xml"/>
 <item id="two" href="two.xhtml" media-type="application/xhtml+xml"/>
 </manifest><spine><itemref idref="one"/><itemref idref="two"/></spine></package>""", ZIP_DEFLATED)
        book.writestr("nav.xhtml", """<html xmlns="http://www.w3.org/1999/xhtml"
 xmlns:epub="http://www.idpf.org/2007/ops"><head><title>Contents</title></head>
 <body><nav epub:type="toc"><ol><li><a href="one.xhtml">First chapter</a></li>
 <li><a href="two.xhtml">Second chapter</a></li></ol></nav></body></html>""", ZIP_DEFLATED)
        for name, heading, marker in zip(("one", "two"), ("First chapter", "Second chapter"), MARKERS):
            book.writestr(f"{name}.xhtml", f"""<html xmlns="http://www.w3.org/1999/xhtml">
 <head><title>{heading}</title></head><body><h1>{heading}</h1><p>{marker}</p></body></html>""", ZIP_DEFLATED)
        book.write(icon, "cover.png", ZIP_DEFLATED)


def dialog_edit_fields(root, titles, labels):
    for dialog in root.iter("node"):
        if dialog.get("class") != "android.app.Dialog" or dialog.get("text") not in titles:
            continue
        for row in dialog.iter("node"):
            for caption, control in pairwise(row):
                if caption.get("text") in labels and control.get("class") == "android.widget.EditText":
                    yield control


def catalog_book_nodes(root, title):
    for row in root.iter("node"):
        if not re.fullmatch(r"book-[a-f0-9]{32}", row.get("resource-id", "")):
            continue
        if any(title in (node.get("text"), node.get("content-desc")) for node in row.iter("node")):
            yield from row.iter("node")


def verified_manifest(path):
    manifest = json.loads(Path(str(path) + ".json").read_text())
    with path.open("rb") as apk:
        digest = hashlib.file_digest(apk, "sha256").hexdigest()
    if path.stat().st_size != manifest["size"] or digest != manifest["sha256"]:
        raise ValueError(f"Размер или SHA-256 APK {path.name} не соответствует манифесту")
    return manifest


def run_smoke(args, report):
    def adb(*command, timeout=15):
        return subprocess.check_output([args.adb, "-s", args.serial, *command], timeout=timeout)

    def find(*labels, part=False, class_name=None, field_in_dialog=None, book_title=None, wait=30):
        deadline = time.monotonic() + wait
        while time.monotonic() < deadline:
            try:
                adb("shell", "uiautomator", "dump", UI_DUMP, timeout=7)
                layout = adb("exec-out", "cat", UI_DUMP, timeout=5)
                (args.artifacts / "last-window.xml").write_bytes(layout)
                root = ET.fromstring(layout)
                if field_in_dialog:
                    nodes = dialog_edit_fields(root, field_in_dialog, labels)
                elif book_title:
                    nodes = catalog_book_nodes(root, book_title)
                else:
                    nodes = root.iter("node")
                for node in nodes:
                    if class_name and node.get("class") != class_name:
                        continue
                    values = (node.get("text", ""), node.get("content-desc", ""))
                    if not field_in_dialog and not any(label in value if part else label == value for label in labels for value in values):
                        continue
                    bounds = tuple(map(int, re.findall(r"\d+", node.get("bounds", ""))))
                    if len(bounds) == 4 and bounds[2] > bounds[0] and bounds[3] > bounds[1]:
                        return bounds
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired, ET.ParseError):
                pass
            time.sleep(0.25)
        raise AssertionError(f"В интерфейсе отсутствует один из элементов {labels!r}")

    def tap(*labels, **options):
        left, top, right, bottom = find(*labels, **options)
        adb("shell", "input", "tap", str((left + right) // 2), str((top + bottom) // 2))

    def launch():
        activity = adb("shell", "cmd", "package", "resolve-activity", "--brief", "-a",
                       "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", PACKAGE).decode().splitlines()[-1]
        assert activity.startswith(PACKAGE + "/"), activity
        adb("shell", "am", "start", "-W", "-n", activity)
        find("Действия каталога", "Catalog actions")

    def check_installed(manifest):
        installed = adb("shell", "dumpsys", "package", PACKAGE).decode()
        assert f"versionName={manifest['version']}\n" in installed
        assert re.search(rf"\bversionCode={int(manifest['version_code'])}\b", installed)
        assert not re.search(r"^\s*(?:pkgFlags|flags)=\[[^\]\n]*\bDEBUGGABLE\b", installed, re.MULTILINE)

    def check_airplane_mode():
        assert adb("shell", "cmd", "connectivity", "airplane-mode").strip() == b"enabled"
        for _ in range(15):
            connectivity = adb("shell", "dumpsys", "connectivity").decode()
            if re.search(r"^Active default network: none\s*$", connectivity, re.MULTILINE):
                return
            time.sleep(0.25)
        raise AssertionError("Эмулятор сохранил активное подключение к сети")

    def import_book(filename):
        tap("Действия каталога", "Catalog actions")
        tap("Выбрать файлы", "Choose files", "Добавить книгу", "Add book", class_name="android.view.MenuItem")
        try:
            tap(filename, wait=8)
        except AssertionError:
            tap("Show roots", "Показать корневые папки")
            tap("Downloads", "Загрузки")
            tap(filename)

    def show_device_books():
        tap("Действия каталога", "Catalog actions")
        tap("На устройстве", "On this device", class_name="android.view.MenuItem")

    def open_shelf_rule_select(*labels, tabs):
        try:
            tap(*labels, wait=5)
        except AssertionError:
            find("Новая коллекция", "New collection", class_name="android.app.Dialog")
            # shortcut: порядок фокуса новой умной полки, убрать при обновлении дерева WebView.
            adb("shell", "input", "keyevent", *(["KEYCODE_TAB"] * tabs), "KEYCODE_SPACE")

    def create_shelf(name, *, smart=False):
        tap("Коллекции", "Collections", class_name="android.widget.Button")
        tap("Создать коллекцию", "New collection", class_name="android.widget.Button")
        tap("Название", "Name", field_in_dialog=("Новая коллекция", "New collection"))
        adb("shell", "input", "text", name.replace(" ", "%s"))
        input_method = adb("shell", "dumpsys", "input_method").decode()
        if re.search(r"\b(?:mInputShown|mIsInputViewShown)=true\b", input_method):
            adb("shell", "input", "keyevent", "KEYCODE_BACK")
        if smart:
            tap("Умная коллекция", "Smart collection", class_name="android.widget.RadioButton")
            open_shelf_rule_select("Поле", "Field", "Жанр", "Genre", "Код жанра", "Genre code", tabs=4)
            tap("Формат", "Format")
            open_shelf_rule_select("Значение", "Value", "Выберите значение", "Choose a value", tabs=1)
            tap("TXT")
        tap("Сохранить", "Save", class_name="android.widget.Button")
        find(name, class_name="android.widget.Button")

    def check_shelf(name, expected, excluded):
        tap("Коллекции", "Collections", class_name="android.widget.Button")
        tap(name, class_name="android.widget.Button")
        find("На устройстве", "On this device")
        find(expected, book_title=expected)
        layout = ET.parse(args.artifacts / "last-window.xml")
        assert next(catalog_book_nodes(layout, excluded), None) is None, f"Чужая книга на полке {name}: {excluded}"

    if not args.serial.startswith("emulator-") or adb("shell", "getprop", "ro.kernel.qemu").strip() != b"1":
        raise ValueError("Требуется отдельный одноразовый Android emulator")
    try:
        if adb("shell", "pm", "path", PACKAGE).strip():
            raise ValueError("Foliowake уже установлен. Для проверки требуется чистый эмулятор.")
    except subprocess.CalledProcessError as error:
        if error.returncode != 1 or error.output.strip():
            raise

    manifest = verified_manifest(args.apk)
    previous = verified_manifest(args.previous_apk) if args.previous_apk else None
    if previous:
        if int(previous["version_code"]) >= int(manifest["version_code"]):
            raise ValueError("Код версии кандидата должен быть выше предыдущего")
        report.update(previous_version=previous["version"], previous_sha256=previous["sha256"])
    report.update(sha256=manifest["sha256"], version=manifest["version"],
                  abi=adb("shell", "getprop", "ro.product.cpu.abi").decode().strip(),
                  sdk=adb("shell", "getprop", "ro.build.version.sdk").decode().strip(),
                  webview=next((line.strip() for line in adb("shell", "dumpsys", "webviewupdate").decode().splitlines()
                                if "Current WebView package" in line), ""))
    try:
        adb("shell", "cmd", "connectivity", "airplane-mode", "enable")
        adb("shell", "svc", "wifi", "disable")
        adb("shell", "svc", "data", "disable")
        check_airplane_mode()
        adb("install", str(args.previous_apk or args.apk), timeout=60)
        check_installed(previous or manifest)
        report["stage"] = "previous_installed" if previous else "installed"
        with tempfile.TemporaryDirectory(prefix="foliowake-android-book-") as directory:
            fixture = Path(directory) / FIXTURE
            make_book(fixture)
            adb("shell", "mkdir", "-p", "/sdcard/Download")
            adb("push", str(fixture), f"/sdcard/Download/{FIXTURE}")
            other = Path(directory) / f"{SHELF_CONTROL}.txt"
            other.write_text("A separate book for the smart shelf.", encoding="utf-8")
            adb("push", str(other), f"/sdcard/Download/{other.name}")
        launch()
        import_book(FIXTURE)
        find(TITLE, class_name="android.widget.Image", part=True)
        tap("Начать чтение", "Start reading")
        find(MARKERS[0], part=True)
        tap("Следующая", "Next")
        find(MARKERS[1], part=True)
        report["stage"] = "reading"
        tap("Инструменты чтения", "Reading tools")
        tap("Поставить закладку", "Add bookmark")
        find("Закладка добавлена", "Bookmark added")
        tap("Вернуться в библиотеку", "Back to library")
        create_shelf(MANUAL_SHELF)
        tap("Библиотека", "Library", class_name="android.widget.Button")
        show_device_books()
        tap("Действия", "Actions", "Действия с книгой", "Book actions", class_name="android.widget.Button", book_title=TITLE)
        tap("Добавить на полку", "Add to shelf", class_name="android.view.MenuItem")
        tap("Добавить", "Add", class_name="android.widget.Button")
        find("Книги добавлены на полку", "Books added to your shelf")
        if previous:
            report["stage"] = "previous_book_bookmark_and_shelf_saved"
            adb("shell", "am", "force-stop", PACKAGE)
            adb("install", "-r", str(args.apk), timeout=60)
            check_installed(manifest)
            report["stage"] = "upgraded"
            check_airplane_mode()
            launch()
        import_book(f"{SHELF_CONTROL}.txt")
        find(SHELF_CONTROL, class_name="android.widget.Image")
        tap("Закрыть сведения", "Close details", class_name="android.widget.Button")
        report["stage"] = "shelf_control_imported"
        create_shelf(SMART_SHELF, smart=True)
        report["stage"] = "shelves_saved"
        adb("shell", "am", "force-stop", PACKAGE)
        launch()
        tap("Действия каталога", "Catalog actions")
        tap("Список", "List", class_name="android.view.MenuItem")
        show_device_books()
        find(SHELF_CONTROL, book_title=SHELF_CONTROL)
        tap(TITLE, book_title=TITLE)
        find(TITLE, class_name="android.widget.Image")
        tap("Продолжить чтение", "Continue reading", "Начать чтение", "Start reading",
            class_name="android.widget.Button")
        find(MARKERS[1], part=True)
        tap("Инструменты чтения", "Reading tools")
        tap("Закладки и заметки", "Bookmarks & notes")
        find("Изменить запись", "Edit annotation")
        report["stage"] = "restored_book_and_bookmark"
        tap("Вернуться в библиотеку", "Back to library")
        check_shelf(MANUAL_SHELF, TITLE, SHELF_CONTROL)
        report["stage"] = "restored_manual_shelf"
        check_shelf(SMART_SHELF, SHELF_CONTROL, TITLE)
        check_airplane_mode()
        report["stage"] = "restored_book_bookmark_and_shelves"
    except Exception:
        for filename, command in (
            ("screenshot.png", ("exec-out", "screencap", "-p")),
            ("logcat.txt", ("logcat", "-d", "-t", "200", "AndroidRuntime:E", "ActivityManager:I", "*:S")),
        ):
            try:
                (args.artifacts / filename).write_bytes(adb(*command))
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                pass
        raise


def signed_qa_baseline(directory, candidate):
    name = "foliowake-0.3.4-android.apk"
    url = "https://github.com/mak-alex/foliowake/releases/download/v0.3.4"
    for asset, size, digest in (
        (name, 72019373, "c42d5bab398280c4fc02963cdb4b2f6fa3bb027e8e01a528e42f7157a1f84e06"),
        (name + ".json", 1796, "6793a3341dc7f2929816ad764ef26d8ec0aa80ba8711bc3128e04ed23b070191"),
    ):
        with urlopen(f"{url}/{asset}", timeout=60) as response:
            data = response.read(size + 1)
        if len(data) != size or hashlib.sha256(data).hexdigest() != digest:
            raise ValueError(f"Неверный размер или SHA-256 опубликованного {asset}")
        (directory / asset).write_bytes(data)

    apksigner = Path(os.environ["ANDROID_HOME"]) / "build-tools/35.0.0/apksigner"

    def certificate(apk):
        output = subprocess.check_output([str(apksigner), "verify", "--print-certs", str(apk)], text=True, timeout=60)
        values = re.findall(r"^Signer #\d+ certificate SHA-256 digest: ([0-9a-fA-F]{64})$", output, re.MULTILINE)
        if len(values) != 1:
            raise ValueError("Ожидался один сертификат подписи APK")
        return values[0].lower()

    baseline = directory / name
    signer = certificate(baseline)
    if certificate(candidate) != signer:
        raise ValueError("Подписи опубликованного APK и APK-кандидата не совпадают")
    return baseline, signer


def main():
    parser = argparse.ArgumentParser(description="Офлайн-проверка подписанного APK Foliowake на одноразовом эмуляторе.")
    parser.add_argument("apk", type=Path)
    parser.add_argument("--previous-apk", type=Path, help="Подписанный предыдущий APK с манифестом .apk.json")
    parser.add_argument("--adb", default="adb")
    parser.add_argument("--serial", required=True)
    parser.add_argument("--artifacts", type=Path, required=True)
    args = parser.parse_args()
    args.artifacts.mkdir(parents=True, exist_ok=True)
    report = {"result": "FAIL", "stage": "preflight"}
    try:
        if os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch" and os.environ.get("GITHUB_REF_NAME") == "codex/release-035-upgrade-qa":
            with tempfile.TemporaryDirectory(prefix="foliowake-upgrade-baseline-") as directory:
                report["stage"] = "verifying_previous_apk"
                args.previous_apk, report["signing_certificate_sha256"] = signed_qa_baseline(Path(directory), args.apk)
                report["stage"] = "preflight"
                run_smoke(args, report)
        else:
            run_smoke(args, report)
        report["result"] = "PASS"
    finally:
        summary = json.dumps(report, ensure_ascii=False, indent=2) + "\n"
        (args.artifacts / "result.json").write_text(summary, encoding="utf-8")
        print(summary, end="")


if __name__ == "__main__":
    main()
