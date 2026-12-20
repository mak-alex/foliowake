import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
from threading import Thread
import time


BOOK_TITLE = "Нативная проверка Foliowake"
PROBE = "nativeprobe"
BOOK_TEXT = f"Текст проверен в нативном ридере Foliowake. {PROBE}"
NOTE_TEXT = "Foliowake native annotation"
OPDS_TITLE = "Книга из тестового OPDS"
OPDS_QUERY = "opdsprobe"
OPDS_TEXT = "Эта строка пришла из каталога OPDS."
OPDS_BOOK = f"{OPDS_TITLE}\n\n{OPDS_TEXT}\n".encode()
AX_UNAVAILABLE = 77


def run_cli(binary, *args):
    return subprocess.run(
        [binary, *args], capture_output=True, check=True, text=True, timeout=30
    ).stdout


def linux_driver(pid, pdf, *, search_opds=False, reopen_opds=False, crash_frame="", narration_position=None, locale_case=None):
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

    def click_at(node):
        bounds = node.queryComponent().getExtents(pyatspi.DESKTOP_COORDS)
        pyatspi.Registry.generateMouseEvent(bounds.x + bounds.width // 2, bounds.y + bounds.height // 2, "b1c")

    def type_into(node, value):
        component = node.queryComponent()
        if not component.grabFocus():
            click_at(node)
        end = time.monotonic() + 5
        while not node.getState().contains(pyatspi.STATE_FOCUSED):
            assert time.monotonic() < end, f"AT-SPI: поле {node.name!r} не получило фокус"
            time.sleep(0.05)
        pyatspi.Registry.generateKeyboardEvent(0, value, pyatspi.KEY_STRING)

    if locale_case is not None:
        language, next_language, from_catalog = locale_case
        labels = {
            "en": ("Library", "Reading", "Start reading", "Back to library", "Filters and navigation", "Settings", "Interface language", "Save settings"),
            "kk": ("Кітапхана", "Оқу", "Оқуды бастау", "Кітапханаға оралу", "Сүзгілер мен навигация", "Баптаулар", "Интерфейс тілі", "Баптауларды сақтау"),
            "ru": ("Библиотека", "Чтение", "Начать чтение", "Вернуться в библиотеку", "Фильтры и навигация", "Настройки", "Язык интерфейса", "Сохранить настройки"),
        }
        library, reading, start, back, drawer, settings, selector, save = labels[language]
        if from_catalog:
            wait_for("Foliowake — " + library)
            wait_for(BOOK_TITLE)
            click(wait_for(start, expected_role="push button"))
        wait_for("Foliowake — " + reading)
        wait_for(BOOK_TEXT, text=True)
        if next_language:
            click(wait_for(back, expected_role="push button"))
            wait_for("Foliowake — " + library)
            click(wait_for("Foliowake · " + drawer, expected_role="push button"))
            click(wait_for(settings, expected_role="push button"))
            combo = wait_for(selector, expected_role="combo box")
            assert combo.queryComponent().grabFocus(), "Language selector could not receive focus."
            end = time.monotonic() + 5
            while not combo.getState().contains(pyatspi.STATE_FOCUSED):
                assert time.monotonic() < end, "Language selector did not receive focus."
                time.sleep(0.05)
            # AT-SPI KEY_SYM uses numeric X keysyms for Home, Down and Tab.
            home, down, tab = 0xff50, 0xff54, 0xff09
            pyatspi.Registry.generateKeyboardEvent(home, None, pyatspi.KEY_SYM)
            for _ in range({"en": 1, "ru": 2, "kk": 3}[next_language]):
                pyatspi.Registry.generateKeyboardEvent(down, None, pyatspi.KEY_SYM)
            pyatspi.Registry.generateKeyboardEvent(tab, None, pyatspi.KEY_SYM)
            click(wait_for(save, expected_role="push button"))
            wait_for("Foliowake — " + labels[next_language][5])
            wait_for(labels[next_language][6], expected_role="combo box")
        return
    if narration_position is not None:
        wait_for("Foliowake — Чтение")
        wait_for("Параметры озвучки")
        click_at(wait_for("Слушать", expected_role="push button"))
        wait_for("Пауза", expected_role="push button")
        end = time.monotonic() + 35
        while narration_position().get("block", 0) < 1:
            assert time.monotonic() < end, "Озвучка не перешла ко второму фрагменту."
            time.sleep(0.1)
        click_at(wait_for("Пауза", expected_role="push button"))
        wait_for("Продолжить озвучку", expected_role="push button")
        return
    if crash_frame:
        wait_for("Foliowake — Библиотека")
        click(wait_for("Foliowake · Фильтры и навигация", expected_role="push button"))
        click(wait_for("Сообщить о сбое", expected_role="push button"))
        preview = wait_for(crash_frame, text=True).queryText().getText(0, -1)
        assert crash_frame in preview and "Linux · amd64" in preview, preview
        assert "PRIVATE-TEST-PATH" not in preview and "synthetic-opaque-panic-message" not in preview
        wait_for("Открыть черновик на GitHub", expected_role="link")
        return
    if reopen_opds:
        wait_for("Foliowake — Чтение")
        wait_for(OPDS_TEXT, text=True)
        click(wait_for("Закладки", expected_role="toggle button"))
        wait_for("Изменить запись", expected_role="push button")
        return
    if search_opds:
        wait_for("Foliowake — Библиотека")
        type_into(wait_for("Название, автор или серия", expected_role="entry"), OPDS_QUERY)
        wait_for("Найдено в OPDS", expected_role="heading")
        wait_for(OPDS_TITLE, expected_role="heading")
        click(wait_for("Скачать TXT", expected_role="push button"))
        wait_for("Предпросмотр книги")
        click(wait_for("Читать", expected_role="push button"))
        wait_for("Foliowake — Чтение")
        wait_for(OPDS_TEXT, text=True)
    elif pdf:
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
    if not pdf and not search_opds:
        click(wait_for("Заметки", expected_role="toggle button"))
        click(wait_for("Новая заметка", expected_role="push button"))
        type_into(wait_for("Заметка", expected_role="entry"), NOTE_TEXT)
        wait_for(NOTE_TEXT, text=True, expected_role="entry")
        click(wait_for("Сохранить", expected_role="push button"))
        wait_for(NOTE_TEXT, text=True)


def test_native_crash_preview(desktop, stage, profile, driver, platform_name):
    frame = "libreshelf/reader.Open"
    private_path = "/PRIVATE-TEST-PATH/book.epub"
    private_message = "synthetic-opaque-panic-message"
    fixture = Path(__file__).resolve().parents[2] / "testdata" / "desktop-synthetic-crash.txt"
    subprocess.run(
        [desktop, "--foliowake-crash-monitor", profile],
        input=fixture.read_bytes(), check=True, timeout=15,
    )
    report = (profile / ".desktop-crash.json").read_text(encoding="utf-8")
    assert json.loads(report)["frames"] == [frame], "В отчёте остались лишние кадры."
    assert private_message not in report and private_path not in report, "В отчёте остались данные паники."
    run_desktop(
        desktop, profile, stage / "crash-preview.log",
        lambda pid, _pdf: driver(pid, False, crash_frame=frame),
    )
    print(f"Native crash preview PASS ({platform_name}): предпросмотр открыт, личные данные исключены.")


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
    def drive(pid, pdf, *, search_opds=False, reopen_opds=False, crash_frame="", locale_case=None):
        if locale_case is not None:
            language, next_language, from_catalog = locale_case
            arguments = [BOOK_TITLE, BOOK_TEXT, "locale", f"{language},{next_language},{int(from_catalog)}"]
        elif crash_frame:
            arguments = ["", crash_frame, "crash-preview"]
        elif search_opds:
            arguments = [OPDS_TITLE, OPDS_TEXT, "opds-search", OPDS_QUERY]
        elif reopen_opds:
            arguments = [OPDS_TITLE, OPDS_TEXT, "opds-offline"]
        else:
            arguments = [BOOK_TITLE, BOOK_TEXT, "pdf" if pdf else "txt"]
        subprocess.run(["swift", helper, str(pid), *arguments], check=True, timeout=55)

    return drive


def run_desktop(desktop, profile, log_file, driver, *args, env=None):
    with log_file.open("w+") as log:
        process = subprocess.Popen(
            [desktop, "--data-dir", profile, "--mobile-listen=", *args], stdout=log, stderr=log, env=env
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


def test_native_opds(cli, desktop, stage, profile, driver, platform_name):
    feed = '<feed xmlns="http://www.w3.org/2005/Atom">'
    paths = {
        "/opds": (
            'application/atom+xml',
            (feed + '<title>Тестовый OPDS</title><link rel="search" href="/search?q={searchTerms}"/></feed>').encode(),
        ),
        f"/search?q={OPDS_QUERY}": (
            'application/atom+xml',
            (feed + f'<title>Результаты</title><entry><id>urn:book:native-opds</id><title>{OPDS_TITLE}</title>'
             '<link rel="http://opds-spec.org/acquisition/open-access" href="/book.txt" type="text/plain"/>'
             '</entry></feed>').encode(),
        ),
        "/book.txt": ("text/plain", OPDS_BOOK),
    }
    visits = []

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            visits.append(self.path)
            if self.path not in paths:
                self.send_error(404)
                return
            content_type, body = paths[self.path]
            self.send_response(200)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_args):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as catalog:
        serving = Thread(target=catalog.serve_forever, daemon=True)
        serving.start()
        try:
            settings = profile / "settings.json"
            config = json.loads(settings.read_text())
            config["default_opds_disabled"] = True
            settings.write_text(json.dumps(config), encoding="utf-8")
            run_cli(
                cli, "import", "--data", profile, "--kind", "opds", "--name", "Тестовый OPDS",
                "--url", f"http://127.0.0.1:{catalog.server_port}/opds", "--register-only",
            )
            run_desktop(
                desktop, profile, stage / "opds.log",
                lambda pid, pdf: driver(pid, pdf, search_opds=True),
            )
        finally:
            catalog.shutdown()
            serving.join()
    assert [path for path in visits if path.startswith("/search?")] == [f"/search?q={OPDS_QUERY}"], visits
    assert visits.count("/book.txt") == 1, visits
    content_id = "sha256:" + hashlib.sha256(OPDS_BOOK).hexdigest()
    notes = json.loads(run_cli(cli, "export-notes", "--data", profile))
    bookmarks = [note for note in notes if note["kind"] == "bookmark" and note["book_title"] == OPDS_TITLE]
    assert len(bookmarks) == 1 and bookmarks[0]["position"]["content_id"] == content_id, (
        f"Закладка книги из OPDS не сохранена: {notes!r}"
    )
    run_desktop(
        desktop, profile, stage / "opds-offline.log",
        lambda pid, _pdf: driver(pid, False, reopen_opds=True),
        "--book-id", bookmarks[0]["book_id"],
    )
    reopened = json.loads(run_cli(cli, "export-notes", "--data", profile))
    assert [note for note in reopened if note["id"] == bookmarks[0]["id"]] == bookmarks
    print(f"Native OPDS PASS ({platform_name}): поиск, скачивание и прежняя закладка после запуска без каталога.")


def test_linux_narration(cli, desktop, stage, profile):
    from contextlib import closing
    import sqlite3

    voices = os.environ.get("LIBRESHELF_NARRATION_DIR")
    assert voices and any((Path(voices) / "providers" / name).is_file() for name in (
        "shtorm-fast-q8.json", "shtorm-slow-q8.json",
    )), "Укажите каталог установленных голосов Shtorm через LIBRESHELF_NARRATION_DIR."
    book = stage / "native-narration.fb2"
    book.write_text('''<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
    <description><title-info><book-title>Проверка озвучки</book-title><lang>ru</lang></title-info></description>
    <body><section><p>Звонок раздался уже за полночь.</p><p>В библиотеке нашли карту старого маяка.</p>
    <p>Затем мы обсудили знакомую историю и решили сверить заметки. С утра проверим другую карту и сравним рисунки.</p>
    </section></body></FictionBook>''', encoding="utf-8")
    run_cli(cli, "import", "--data", profile, "--id", "native-narration", "--path", book)
    item, = json.loads(run_cli(cli, "list", "--data", profile, "--format", "fb2"))["items"]

    def position():
        with closing(sqlite3.connect((profile / "catalog.sqlite").as_uri() + "?mode=ro", uri=True)) as connection:
            row = connection.execute(
                "SELECT position FROM reading_states WHERE book_id=? AND account_id=''", (item["id"],),
            ).fetchone()
        return json.loads(row[0]) if row else {}

    run_desktop(desktop, profile, stage / "narration.log",
                lambda pid, _pdf: linux_driver(pid, False, narration_position=position),
                "--book-id", item["id"])
    saved = position()
    assert saved.get("block", 0) >= 1, saved
    assert saved["content_id"] == "sha256:" + hashlib.sha256(book.read_bytes()).hexdigest(), saved
    print("Native narration PASS (Linux): Shtorm дошёл до второго фрагмента, пауза и сохранённая позиция подтверждены.")


def test_native_locales(cli, desktop, driver, platform_name):
    # Give only the Linux test windows a deterministic system language (English in WebKit).
    env = dict(os.environ, LC_ALL="C.UTF-8", LANG="C.UTF-8", LANGUAGE="") if platform_name == "Linux" else None
    first_language = "en" if platform_name == "Linux" else "system"
    with tempfile.TemporaryDirectory(prefix="foliowake-native-locales-") as directory:
        stage = Path(directory)
        profile = stage / "profile"
        book = stage / f"{BOOK_TITLE}.txt"
        original = f"{BOOK_TITLE}\n\n{BOOK_TEXT}\n".encode()
        book.write_bytes(original)
        run_cli(cli, "import", "--data", profile, "--id", "locale-test", "--path", book)
        settings = profile / "settings.json"
        config = json.loads(settings.read_text(encoding="utf-8"))
        assert config["appearance"]["language"] == "system"
        config["default_opds_disabled"] = True
        settings.write_text(json.dumps(config), encoding="utf-8")
        book_id = json.loads(run_cli(cli, "list", "--data", profile))["items"][0]["id"]
        for language, next_language, from_catalog in [(first_language, "kk", True), ("kk", "ru", False), ("ru", "en", False), ("en", "", False)]:
            try:
                run_desktop(desktop, profile, stage / f"{language}-{next_language}.log",
                            lambda pid, _pdf: driver(pid, False, locale_case=(language, next_language, from_catalog)),
                            *([] if from_catalog else ["--book-id", book_id]), env=env)
            finally:
                saved_language = json.loads(settings.read_text(encoding="utf-8"))["appearance"]["language"]
                print(f"Persisted interface language: {saved_language}")
            assert saved_language == (next_language or language)
            print(f"Native {platform_name} locale PASS: {language} reading, {next_language or language} persisted.")
        assert book.read_bytes() == original
        run_cli(cli, "verify", "--data", profile)


def test_native(cli, desktop):
    platform_name = platform.system()
    driver = macos_driver() if platform_name == "Darwin" else linux_driver
    test_native_locales(cli, desktop, driver, platform_name)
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
        test_native_opds(cli, desktop, stage, profile, driver, platform_name)
        test_native_crash_preview(desktop, stage, profile, driver, platform_name)
        if platform_name == "Linux" and os.environ.get("FOLIOWAKE_TEST_NATIVE_NARRATION") == "1":
            test_linux_narration(cli, desktop, stage, profile)
        run_cli(cli, "verify", "--data", profile)
        checks = "текст TXT, страница 2 PDF и закладки после выхода"
        if platform_name == "Linux":
            checks += ", заметка из нативного окна"
        print(f"Native MyGo PASS ({platform_name}): {checks}.")


if __name__ == "__main__":
    os.environ.setdefault("GTK_MODULES", "atk-bridge")
    test_native(*(str(Path(argument).resolve()) for argument in sys.argv[1:]))
