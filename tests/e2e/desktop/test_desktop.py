import hashlib
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import time


BOOK_TITLE = "Нативная проверка Foliowake"
PROBE = "nativeprobe"
BOOK_TEXT = f"Текст проверен в нативном ридере Foliowake. {PROBE}"
NOTE_TEXT = "Foliowake native annotation"
AX_UNAVAILABLE = 77


def run_cli(binary, *args):
    return subprocess.run(
        [binary, *args], capture_output=True, check=True, text=True, timeout=30
    ).stdout


def linux_driver(pid, pdf):
    import pyatspi

    def wait_for(pattern, text=False, expected_role=None):
        end = time.monotonic() + 15
        observed = []
        while time.monotonic() < end:
            observed = []
            desktop = pyatspi.Registry.getDesktop(0)
            pending = [
                app for app in desktop if app is not None and app.get_process_id() == pid
            ]
            for _ in range(2500):
                if not pending:
                    break
                node = pending.pop()
                try:
                    name = node.name or ""
                    role = node.getRoleName()
                    if pattern in name and (expected_role is None or role == expected_role):
                        return node
                    if name:
                        observed.append(f"{role}: {name}")
                    if text:
                        try:
                            value = node.queryText().getText(0, -1)
                            if pattern in value and (expected_role is None or role == expected_role):
                                return node
                        except (NotImplementedError, RuntimeError):
                            pass
                    pending.extend(reversed([child for child in node if child is not None]))
                except (LookupError, RuntimeError):
                    pass
            time.sleep(0.15)
        raise AssertionError(f"AT-SPI: не найдено {pattern!r}. Последнее дерево: {observed}")

    def click(node):
        actions = node.queryAction()
        for index in range(actions.nActions):
            if actions.getName(index).lower() in ("click", "press"):
                if actions.doAction(index):
                    return
        raise AssertionError(f"AT-SPI: не удалось нажать {node.name!r}")

    def type_into(node, value):
        component = node.queryComponent()
        if not component.grabFocus():
            bounds = component.getExtents(pyatspi.DESKTOP_COORDS)
            pyatspi.Registry.generateMouseEvent(bounds.x + bounds.width // 2, bounds.y + bounds.height // 2, "b1c")
        end = time.monotonic() + 5
        while not node.getState().contains(pyatspi.STATE_FOCUSED):
            assert time.monotonic() < end, f"AT-SPI: поле {node.name!r} не получило фокус"
            time.sleep(0.05)
        pyatspi.Registry.generateKeyboardEvent(0, value, pyatspi.KEY_STRING)

    if pdf:
        wait_for("Foliowake — Чтение")
        wait_for("Страница 2", expected_role="image")
    else:
        wait_for("Foliowake — Библиотека")
        wait_for(BOOK_TITLE)
        click(wait_for("Начать чтение"))
        wait_for("Foliowake — Чтение")
        wait_for("Текст книги")
        # Текст должен появиться в документе главы до открытия результатов поиска.
        wait_for(BOOK_TEXT, text=True)
        type_into(wait_for("Поиск в книге", expected_role="entry"), PROBE)
        wait_for(BOOK_TEXT, expected_role="push button")
    click(wait_for("Закладки", expected_role="toggle button"))
    click(wait_for("Добавить закладку", expected_role="push button"))
    wait_for("Изменить запись", expected_role="push button")
    if not pdf:
        click(wait_for("Заметки", expected_role="toggle button"))
        click(wait_for("Новая заметка", expected_role="push button"))
        type_into(wait_for("Заметка", expected_role="entry"), NOTE_TEXT)
        wait_for(NOTE_TEXT, text=True, expected_role="entry")
        click(wait_for("Сохранить", expected_role="push button"))
        wait_for(NOTE_TEXT, text=True)


def macos_driver():
    helper = str(Path(__file__).with_name("macos_accessibility.swift"))
    session = subprocess.run(["launchctl", "managername"], capture_output=True, text=True, timeout=5)
    if session.stdout.strip() != "Aqua":
        print("SKIP native macOS: нет графической сессии Aqua.", file=sys.stderr)
        raise SystemExit(AX_UNAVAILABLE)
    available = subprocess.run(["swift", helper, "--check"], timeout=20)
    if available.returncode == AX_UNAVAILABLE:
        raise SystemExit(AX_UNAVAILABLE)
    available.check_returncode()
    return lambda pid, pdf: subprocess.run(
        ["swift", helper, str(pid), BOOK_TITLE, BOOK_TEXT, "pdf" if pdf else "txt"], check=True, timeout=55
    )


def run_desktop(desktop, profile, log_file, driver, *args):
    with log_file.open("w+") as log:
        process = subprocess.Popen(
            [desktop, "--data-dir", profile, "--mobile-listen=", *args], stdout=log, stderr=log
        )
        try:
            driver(process.pid, bool(args))
            assert process.poll() is None, "Оконный процесс завершился до проверки ридера"
        except Exception:
            log.seek(0)
            print(log.read(), file=sys.stderr)
            raise
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)
        assert process.returncode == 0, f"MyGo завершился с кодом {process.returncode}"


def test_native(cli, desktop):
    platform_name = platform.system()
    driver = macos_driver() if platform_name == "Darwin" else linux_driver
    with tempfile.TemporaryDirectory(prefix="libreshelf-native-") as directory:
        stage = Path(directory)
        profile = stage / "profile"
        book = stage / f"{BOOK_TITLE}.txt"
        original = f"{BOOK_TITLE}\n\n{BOOK_TEXT}\n".encode()
        book.write_bytes(original)
        run_cli(cli, "import", "--data", profile, "--id", "native", "--path", book)
        settings = profile / "settings.json"
        config = json.loads(settings.read_text(encoding="utf-8"))
        config["appearance"]["language"] = "ru"
        settings.write_text(json.dumps(config), encoding="utf-8")
        run_desktop(desktop, profile, stage / "txt.log", driver)
        notes = json.loads(run_cli(cli, "export-notes", "--data", profile))
        content_id = "sha256:" + hashlib.sha256(original).hexdigest()
        assert any(
            note["kind"] == "bookmark"
            and note["book_title"] == BOOK_TITLE
            and note["position"]["content_id"] == content_id
            for note in notes
        ), f"Закладка нативного ридера не сохранена: {notes!r}"
        if platform_name == "Linux":
            assert any(
                note["kind"] == "note"
                and note["text"] == NOTE_TEXT
                and note["book_title"] == BOOK_TITLE
                and note["position"]["content_id"] == content_id
                for note in notes
            ), f"Заметка из окна Linux не найдена после выхода: {notes!r}"
        assert book.read_bytes() == original
        pdf = Path(__file__).resolve().parents[2] / "testdata" / "scanned-two-pages.pdf"
        pdf_bytes = pdf.read_bytes()
        run_cli(cli, "import", "--data", profile, "--id", "native-pdf", "--path", pdf)
        scan_id = json.loads(run_cli(cli, "list", "--data", profile, "--format", "pdf"))["items"][0]["id"]
        run_desktop(desktop, profile, stage / "pdf.log", driver, "--book-id", scan_id, "--page", "2")
        notes = json.loads(run_cli(cli, "export-notes", "--data", profile))
        assert any(
            note["kind"] == "bookmark" and note["book_id"] == scan_id and note["position"]["page"] == 2
            for note in notes
        ), f"Закладка на физической странице 2 не сохранена: {notes!r}"
        assert pdf.read_bytes() == pdf_bytes
        run_cli(cli, "verify", "--data", profile)
        checks = "текст TXT, страница 2 PDF и закладки после выхода"
        if platform_name == "Linux":
            checks += ", заметка из нативного окна"
        print(f"Native MyGo PASS ({platform_name}): {checks}.")


if __name__ == "__main__":
    os.environ.setdefault("GTK_MODULES", "atk-bridge")
    test_native(*(str(Path(argument).resolve()) for argument in sys.argv[1:]))
