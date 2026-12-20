import argparse
import hashlib
import json
import re
import shlex
import ssl
import subprocess
import tempfile
import time
import xml.etree.ElementTree as ET
from itertools import pairwise
from pathlib import Path
from urllib.parse import urlencode, urlsplit
from urllib.request import Request, urlopen
from zipfile import ZIP_DEFLATED, ZipFile


PACKAGE = "org.libreshelf.android"
TITLE = "Foliowake E2E Offline"
MARKERS = ("The first offline page is visible.", "The second offline page is visible.")
UI_DUMP = "/sdcard/foliowake-e2e-window.xml"
FIXTURE = "foliowake-e2e-offline.epub"
SHELF_CONTROL = "Foliowake Shelf Control"
PDF_FIXTURE = "pdf-annotation-export.pdf"
MANUAL_SHELF = "Offline Manual Shelf"
SMART_SHELF = "Offline Smart Shelf"


def fixture_server_tls(server, profile):
    address = urlsplit(server)
    assert address.scheme == "https" and address.hostname and address.port and not address.path
    # The temporary server creates its own key. Verify the served public key against it before sending its owner credential.
    certificate = ssl.get_server_certificate((address.hostname, address.port), timeout=8)
    public_pem = subprocess.check_output(["openssl", "x509", "-pubkey", "-noout"], input=certificate.encode())
    public = subprocess.check_output(["openssl", "pkey", "-pubin", "-outform", "DER"], input=public_pem)
    expected = subprocess.check_output(["openssl", "pkey", "-in", str(profile / ".mobile-tls-key"), "-pubout", "-outform", "DER"])
    assert public == expected, "The temporary server certificate does not match its generated key"
    context = ssl.create_default_context(cadata=certificate)
    owner = (profile / ".mobile-access").read_text().strip()
    assert re.fullmatch(r"[A-Za-z0-9_-]{43}", owner), "Invalid temporary server access key"
    return context, owner, public


def device_invitation(server, profile):
    context, owner, public = fixture_server_tls(server, profile)
    request = Request(server + "/api/v1/auth/device-invites", data=b"{}", method="POST", headers={
        "X-LibreShelf-Client": "test", "Content-Type": "application/json", "Authorization": "Bearer " + owner,
    })
    with urlopen(request, timeout=8, context=context) as response:
        value = json.load(response)
    invite = value.get("invite", "")
    assert re.fullmatch(r"[A-Za-z0-9_-]{43}", invite), "Invalid temporary device invitation"
    return "libreshelf://device?" + urlencode({"server": server, "pin": hashlib.sha256(public).hexdigest(), "invite": invite})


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


def check_narration_idle_start(adb):
    original = adb("shell", "pidof", PACKAGE).strip()
    assert original, "Приложение должно быть запущено перед проверкой сервиса"
    timeout = b"ForegroundServiceDidNotStartInTimeException"
    previous_timeouts = adb("logcat", "-b", "crash", "-d").count(timeout)
    adb("shell", "am", "start-foreground-service", "-n", f"{PACKAGE}/dev.mygo.LibreShelfNarrationService")
    # Allow longer than the timeout observed on the Android 16 test AVD.
    deadline = time.monotonic() + 36
    while time.monotonic() < deadline:
        try:
            current = adb("shell", "pidof", PACKAGE).strip()
        except subprocess.CalledProcessError as error:
            if error.returncode != 1:
                raise
            current = b""
        assert current == original, "Неактивный сервис озвучки завершил Foliowake"
        time.sleep(.5)
    assert adb("logcat", "-b", "crash", "-d").count(timeout) == previous_timeouts, "Android остановил сервис озвучки"
    services = adb("shell", "dumpsys", "activity", "services", PACKAGE)
    assert b"LibreShelfNarrationService" not in services, "Неактивный сервис озвучки не остановился"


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
                    if labels and not field_in_dialog and not any(label in value if part else label == value for label in labels for value in values):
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
        find("Действия каталога", "Catalog actions", "Каталог әрекеттері")

    def activity_events():
        events = adb("logcat", "-b", "events", "-d", "-s", "wm_destroy_activity", "wm_create_activity", "wm_on_destroy_called", "wm_on_create_called")
        relevant = [line for line in events.splitlines() if PACKAGE.encode() in line or b"dev.mygo.MyGoActivity" in line]
        (args.artifacts / "lifecycle-events.txt").write_bytes(b"\n".join(relevant) + b"\n")
        return (sum(b"wm_destroy_activity" in line or b"wm_on_destroy_called" in line for line in relevant),
                sum(b"wm_create_activity" in line or b"wm_on_create_called" in line for line in relevant))

    def open_native_address():
        tap("Foliowake · Filters and navigation", "Foliowake · Фильтры и навигация")
        tap("Settings", "Настройки", class_name="android.widget.Button")
        tap("Appearance", "Внешний вид", class_name="android.view.View")
        tap("Server", "Сервер")
        tap("Connect a server", "Подключить сервер")
        find("Server address or link", "Адрес сервера или ссылка")
        placeholder = "192.168.1.12:7410"
        tap(placeholder, part=True, class_name="android.widget.Button")
        find(placeholder, class_name="android.widget.EditText")
        time.sleep(1)  # Let the real IME finish attaching to the new EditText.
        return placeholder

    def check_native_address_input():
        # Use Android keyboard events and the real EditText clipboard, without setting app state through adb.
        placeholder = open_native_address()
        address = "https://192.168.2.123:7411"
        report["address_input_progress"] = 0
        for index, char in enumerate(address):
            adb("shell", "input", "text", char)
            time.sleep(.15)
            if (index + 1) % 4 == 0 or index + 1 == len(address):
                find(address[:index+1], class_name="android.widget.EditText", wait=8)
                report["address_input_progress"] = index + 1
        adb("shell", "input", "keycombination", "KEYCODE_CTRL_LEFT", "KEYCODE_A")
        adb("shell", "input", "keycombination", "KEYCODE_CTRL_LEFT", "KEYCODE_C")
        adb("shell", "input", "keyevent", "KEYCODE_FORWARD_DEL")
        find(placeholder, class_name="android.widget.EditText")
        adb("shell", "input", "keycombination", "KEYCODE_CTRL_LEFT", "KEYCODE_V")
        find(address, class_name="android.widget.EditText")
        report["address_paste"] = True
        tap("Done", "Готово", class_name="android.widget.Button")
        find(address, part=True, class_name="android.widget.Button")
        tap(address, part=True, class_name="android.widget.Button")
        find(address, class_name="android.widget.EditText")
        adb("shell", "input", "text", "wrong")
        find(address + "wrong", class_name="android.widget.EditText")
        tap("Cancel", "Отмена", class_name="android.widget.Button")
        find(address, part=True, class_name="android.widget.Button")
        tap(address, part=True, class_name="android.widget.Button")
        find(address, class_name="android.widget.EditText")
        adb("shell", "input", "text", "wrong")
        find(address + "wrong", class_name="android.widget.EditText")
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        try:
            find(address, part=True, class_name="android.widget.Button", wait=3)
        except AssertionError:
            adb("shell", "input", "keyevent", "KEYCODE_BACK")
            find(address, part=True, class_name="android.widget.Button")
        report["address_cancel_back"] = True
        tap(address, part=True, class_name="android.widget.Button")
        find(address, class_name="android.widget.EditText")
        adb("shell", "input", "keycombination", "KEYCODE_CTRL_LEFT", "KEYCODE_A")
        adb("shell", "input", "text", "https://8.8.8.8")
        find("https://8.8.8.8", class_name="android.widget.EditText")
        tap("Done", "Готово", class_name="android.widget.Button")
        tap("Connect device", "Подключить устройство", class_name="android.widget.Button")
        find("private IPv4", "частный IPv4", part=True)
        tap("https://8.8.8.8", part=True, class_name="android.widget.Button")
        find("https://8.8.8.8", class_name="android.widget.EditText")
        adb("shell", "input", "keyevent", "KEYCODE_ENTER")
        find("private IPv4", "частный IPv4", part=True)
        find("https://8.8.8.8", part=True, class_name="android.widget.Button")
        report["address_explicit_submit"] = True
        return_from_native_setup("https://8.8.8.8")
        assert PACKAGE.encode() not in adb("logcat", "-b", "events", "-d", "-s", "am_anr"), "Native address input triggered an ANR"
        report["address_input"] = True

    def check_native_address_lifecycle():
        placeholder = open_native_address()
        adb("shell", "input", "text", "draft")
        find(class_name="android.widget.EditText")
        root = ET.parse(args.artifacts / "last-window.xml")
        draft = next(node.get("text", "") for node in root.iter("node") if node.get("class") == "android.widget.EditText")
        assert draft and draft != placeholder, "The lifecycle test requires an uncommitted native draft"
        original_pid = adb("shell", "pidof", PACKAGE).strip()
        destroyed, created = activity_events()
        activity = adb("shell", "cmd", "package", "resolve-activity", "--brief", "-a",
                       "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", PACKAGE).decode().splitlines()[-1]
        assert activity.startswith(PACKAGE + "/"), activity
        # Android finishes the old Activity and creates a new task root without force-stopping the app.
        adb("shell", "am", "start", "-W", "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER",
            "-f", "0x10008000", "-n", activity)
        for _ in range(45):
            next_destroyed, next_created = activity_events()
            if next_destroyed > destroyed and next_created > created:
                break
            time.sleep(.5)
        else:
            raise AssertionError("Android did not destroy and recreate the Activity")
        find(placeholder, part=True, class_name="android.widget.Button")
        assert adb("shell", "pidof", PACKAGE).strip() == original_pid, "The test requires an Activity recreation in the same app process"
        tree = ET.parse(args.artifacts / "last-window.xml")
        assert any(node.get("class") == "android.widget.Button" and placeholder in (node.get("text", "") + node.get("content-desc", "")) and node.get("enabled") == "true" for node in tree.iter("node")), "The recreated address button stayed disabled"
        report["address_after_activity_enabled"] = True
        for attempt in range(4):
            tap(placeholder, part=True, class_name="android.widget.Button")
            try:
                find(placeholder, class_name="android.widget.EditText", wait=6)
                break
            except AssertionError:
                if attempt == 3:
                    # Distinguish an address editor problem from the whole native surface losing input.
                    tap("Account", "Учётная запись", class_name="android.widget.Button")
                    try:
                        find("Username or email", "Никнейм или почта", wait=6)
                        report["other_native_control_responsive"] = True
                    except AssertionError:
                        report["other_native_control_responsive"] = False
                    raise AssertionError("The recreated address button did not reopen the native dialog") from None
        tap("Cancel", "Отмена", class_name="android.widget.Button")
        report["address_activity_recreated"] = True
        return_from_native_setup(placeholder)

    def return_from_native_setup(address):
        find(address, part=True, class_name="android.widget.Button")
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        find("Connect a server", "Подключить сервер")
        for attempt in range(4):
            tap("Library", "Библиотека", class_name="android.widget.Button")
            try:
                find("Catalog actions", "Действия каталога", wait=8)
                break
            except AssertionError:
                if attempt == 3:
                    raise

    def check_nearby_intent():
        # Приглашение синтетическое; сетевое соединение не запускается.
        def open_invitation(role):
            expires = int(time.time()) + 90
            query = {"address": "192.168.1.2:43210", "pin": "0" * 64,
                     "code": "A" * 43, "role": role, "expires": expires}
            link = "foliowake://transfer?" + urlencode(sorted(query.items()))
            intent = ("-a", "android.intent.action.VIEW", "-c", "android.intent.category.BROWSABLE", "-d", shlex.quote(link), PACKAGE)
            activity = adb("shell", "cmd", "package", "resolve-activity", "--brief", *intent).decode().splitlines()[-1]
            assert activity.startswith(PACKAGE + "/"), "Android не зарегистрировал приглашение Foliowake"
            output = adb("shell", "am", "start", "-W", *intent).decode()
            assert "Error:" not in output, "Android не открыл приглашение в Foliowake"
            return link

        adb("shell", "am", "force-stop", PACKAGE)
        link = open_invitation(1)
        find("Подключиться по приглашению", "Connect with invitation")
        find(link, class_name="android.widget.EditText")
        tap("Готово", "Done")
        open_invitation(2)
        find("Приглашение получено. Выберите скачанную книгу", "Invitation received. Select a downloaded book", part=True)
        tap("Готово", "Done")
        find("Действия каталога", "Catalog actions")

    def check_airplane_mode():
        assert adb("shell", "cmd", "connectivity", "airplane-mode").strip() == b"enabled"
        for _ in range(15):
            connectivity = adb("shell", "dumpsys", "connectivity").decode()
            if re.search(r"^Active default network: none\s*$", connectivity, re.MULTILINE):
                return
            time.sleep(0.25)
        raise AssertionError("Эмулятор сохранил активное подключение к сети")

    def import_book(filename):
        tap("Действия каталога", "Catalog actions", "Каталог әрекеттері")
        tap("Выбрать файлы", "Choose files", "Файлдарды таңдау", "Добавить книгу", "Add book", "Кітап қосу", class_name="android.view.MenuItem")
        try:
            tap(filename, wait=8)
        except AssertionError:
            tap("Show roots", "Показать корневые папки")
            tap("Downloads", "Загрузки")
            tap(filename)

    def show_device_books():
        tap("Действия каталога", "Catalog actions", "Каталог әрекеттері")
        tap("На устройстве", "On this device", "Осы құрылғыда", class_name="android.view.MenuItem")

    def set_interface_language(target):
        tap("Foliowake · Фильтры и навигация", "Foliowake · Filters and navigation", "Foliowake · Сүзгілер мен навигация")
        tap("Настройки", "Settings", "Баптаулар", class_name="android.widget.Button")
        # Compact Android settings use a scrollable Appearance section without a search field.
        width, height = map(int, re.findall(r"(\d+)x(\d+)", adb("shell", "wm", "size").decode())[-1])
        for attempt in range(5):
            try:
                tap("Как в системе", "System language", "Жүйе тілі", "Русский", "English", "Қазақша", wait=3,
                    class_name="android.view.View")
            except AssertionError:
                if attempt == 4:
                    raise
                adb("shell", "input", "swipe", str(width // 2), str(height * 4 // 5),
                    str(width // 2), str(height * 2 // 5), "350")
                continue
            try:
                tap(target, wait=5)
                break
            except AssertionError:
                # Opening the system select can be interrupted by an asynchronous settings refresh.
                if attempt == 4:
                    raise
        tap("Сохранить настройки", "Save settings", "Баптауларды сақтау", class_name="android.widget.Button")
        find({"Қазақша": "Баптаулар сақталды", "Русский": "Настройки сохранены", "English": "Settings saved"}[target])
        tap("Библиотека", "Library", "Кітапхана", class_name="android.widget.Button")

    def check_replacement(manifest):
        launch()
        import_book(FIXTURE)
        tap("Начать чтение", "Start reading")
        find(MARKERS[0], part=True)
        tap("Следующая", "Next")
        find(MARKERS[1], part=True)
        tap("Вернуться в библиотеку", "Back to library")
        set_interface_language("Қазақша")
        find("Каталог әрекеттері")
        adb("shell", "am", "force-stop", PACKAGE)
        assert b"Success" in adb("install", "-r", str(args.apk), timeout=90)
        check_installed(manifest)
        launch()
        find("Каталог әрекеттері")
        show_device_books()
        tap(TITLE, book_title=TITLE)
        tap("Оқуды жалғастыру", "Оқуды бастау", class_name="android.widget.Button")
        find(MARKERS[1], part=True)
        check_airplane_mode()
        report["replacement_locale"] = "kk"
        report["replacement_book_restored"] = True

    def check_share_chooser():
        def wait_chooser(name):
            deadline = time.monotonic() + 20
            while time.monotonic() < deadline:
                activities = adb("shell", "dumpsys", "activity", "activities").decode()
                if re.search(r"(?:topResumedActivity|mResumedActivity).*ChooserActivity", activities):
                    adb("shell", "uiautomator", "dump", UI_DUMP, timeout=7)
                    (args.artifacts / f"share-{name}-chooser.xml").write_bytes(adb("exec-out", "cat", UI_DUMP))
                    (args.artifacts / f"share-{name}-chooser.png").write_bytes(adb("exec-out", "screencap", "-p"))
                    return
                time.sleep(.3)
            raise AssertionError(f"Android did not open the {name} chooser")

        set_interface_language("Қазақша")
        tap("Каталог әрекеттері")
        tap("Осы құрылғыда", class_name="android.view.MenuItem")
        tap("Кітап әрекеттері", "Әрекеттер", class_name="android.widget.Button", book_title=TITLE)
        tap("Кітаппен бөлісу", class_name="android.view.MenuItem")
        wait_chooser("book")
        # Android may show a file preview or only grant its content URI to the chooser.
        preview = (args.artifacts / "share-book-chooser.xml").read_text(encoding="utf-8")
        if FIXTURE not in preview:
            grants = adb("shell", "dumpsys", "uri_grants").decode()
            assert FIXTURE in grants, "The chooser lost the original book filename"
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        find("Каталог әрекеттері")
        tap("Каталог әрекеттері")
        tap("Foliowake қолданбасын бөлісу", class_name="android.view.MenuItem")
        tap("Сілтемені жіберу", class_name="android.widget.Button")
        wait_chooser("link")
        find("mak-alex.github.io", part=True)
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        find("Каталог әрекеттері")
        check_airplane_mode()

    def check_offline_locales():
        adb("shell", "am", "force-stop", PACKAGE)
        launch()
        find("Каталог әрекеттері")
        show_device_books()
        tap(TITLE, book_title=TITLE)
        tap("Оқуды жалғастыру", "Оқуды бастау", class_name="android.widget.Button")
        find(MARKERS[1], part=True)
        tap("Кітапханаға оралу")
        set_interface_language("Русский")
        find("Действия каталога")
        import_book(PDF_FIXTURE)
        tap("Начать чтение")
        find("Страница 1", part=True)
        tap("Инструменты чтения")
        tap("Текст", class_name="android.widget.Button")
        find("Marked phrase stays selectable", part=True)
        tap("Вернуться в библиотеку")
        set_interface_language("English")
        find("Catalog actions")
        check_airplane_mode()

    def check_reconnect(server, profile, direct=False):
        def server_settings():
            tap("Foliowake · Сүзгілер мен навигация")
            tap("Баптаулар", class_name="android.widget.Button")
            try:
                find("Үй сервері", wait=3)
            except AssertionError:
                tap("Сыртқы көрініс", class_name="android.view.View")
                tap("Сервер")
                find("Үй сервері")

        def enable_network():
            adb("shell", "cmd", "connectivity", "airplane-mode", "disable")
            adb("shell", "svc", "wifi", "enable")
            for _ in range(60):
                state = adb("shell", "dumpsys", "connectivity").decode()
                if re.search(r"^Active default network: \d+\s*$", state, re.MULTILINE):
                    return
                time.sleep(.5)
            raise AssertionError("Android Wi-Fi did not reconnect")

        set_interface_language("Қазақша")
        enable_network()
        if direct:
            context, owner, _ = fixture_server_tls(server, profile)
            def device_ids():
                request = Request(server + "/api/v1/auth/devices", headers={
                    "X-LibreShelf-Client": "test", "Authorization": "Bearer " + owner,
                })
                with urlopen(request, timeout=8, context=context) as response:
                    profiles = json.load(response)
                return {value["id"] for value in profiles}
            before = device_ids()
            assert not before, "Temporary server already has devices"
            report["stage"] = "direct_address_input"
            server_settings()
            tap("Серверге қосылу")
            tap("Сервер мекенжайы не сілтеме", part=True, class_name="android.widget.Button")
            find(class_name="android.widget.EditText")
            time.sleep(1)
            adb("shell", "input", "keycombination", "KEYCODE_CTRL_LEFT", "KEYCODE_A")
            adb("shell", "input", "keyevent", "KEYCODE_FORWARD_DEL")
            find("192.168.1.12:7410", class_name="android.widget.EditText")
            adb("shell", "input", "text", server)
            find(server, class_name="android.widget.EditText")
            report["direct_address_typed_exactly"] = True
            tap("Дайын", class_name="android.widget.Button")
            find(server, part=True, class_name="android.widget.Button")
            tap("Құрылғыны қосу", class_name="android.widget.Button")
        else:
            report["stage"] = "reconnect_invitation"
            link = device_invitation(server, profile)
            try:
                output = adb("shell", "am", "start", "-W", "-a", "android.intent.action.VIEW", "-c",
                             "android.intent.category.BROWSABLE", "-d", shlex.quote(link), PACKAGE)
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                raise AssertionError("Android could not open the temporary device invitation") from None
            assert b"Error:" not in output, "Android did not open the temporary device invitation"
            find("Foliowake шақыруы")
            find(urlsplit(server).netloc, part=True)
            tap("Қосу", class_name="android.widget.Button")
        report["stage"] = "reconnect_connect"
        find("Каталог әрекеттері", wait=60)
        server_settings()
        find("Сервер қосылды", wait=60)
        if direct:
            connected = device_ids()
            assert len(connected - before) == 1, "The temporary server did not register the directly connected device"
            report["direct_device_profile_verified"] = True
        report["stage"] = "reconnect_offline"
        adb("shell", "cmd", "connectivity", "airplane-mode", "enable")
        adb("shell", "svc", "wifi", "disable")
        adb("shell", "svc", "data", "disable")
        check_airplane_mode()
        find("Офлайн · сервер қолжетімсіз", wait=60)
        enable_network()
        find("Сервер қосылды", wait=60)
        if direct:
            assert device_ids() == connected, "The server device profile changed after Wi-Fi restoration"
            report["direct_profile_same_after_reconnect"] = True
        report["stage"] = "reconnect_restored"
        tap("Кітапхана", class_name="android.widget.Button")
        show_device_books()
        tap(TITLE, book_title=TITLE)
        tap("Оқуды жалғастыру", "Оқуды бастау", class_name="android.widget.Button")
        find(MARKERS[1], part=True)
        adb("shell", "cmd", "connectivity", "airplane-mode", "enable")
        adb("shell", "svc", "wifi", "disable")
        adb("shell", "svc", "data", "disable")
        check_airplane_mode()
        report["reconnect_locale"] = "kk"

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

    def check_crash_preview():
        previous = adb("shell", "pidof", PACKAGE).decode().strip()
        assert re.fullmatch(r"[1-9]\d*", previous), "Ожидался один PID проверяемого приложения"
        adb("shell", "am", "crash", previous)
        event = re.compile(rf"\bpid={previous}\b[^\r\n]*\r?\n\s*process={re.escape(PACKAGE)}\s+reason=4\b")
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            history = adb("shell", "dumpsys", "activity", "exit-info", PACKAGE).decode()
            if event.search(history):
                break
            time.sleep(0.25)
        else:
            raise AssertionError("Android не зарегистрировал сбой тестового процесса")

        launch()
        current = adb("shell", "pidof", PACKAGE).decode().strip()
        assert re.fullmatch(r"[1-9]\d*", current) and current != previous, "APK не запустил новый процесс"
        tap("Посмотреть", "Review", "Қарау", class_name="android.widget.Button")
        find("Диагностические данные", "Crash diagnostics", "Ақауды диагностикалау деректері", part=True)
        root = ET.parse(args.artifacts / "last-window.xml")
        preview = next((node.get("text", "") for node in root.iter("node")
                        if node.get("class") == "android.widget.EditText" and node.get("text", "").startswith("Foliowake ")), "")
        assert f"Foliowake {report['version']}" in preview and f"(API {report['sdk']})" in preview
        assert any(reason in preview for reason in ("Необработанное исключение Android",
                     "Unhandled Android exception", "Өңделмеген Android ерекшелігі")), "Нет причины системного сбоя"
        assert ("UTC" in preview and not re.search(
            rf"{re.escape(TITLE)}|{re.escape(SHELF_CONTROL)}|/data/|/sdcard/|\.epub\b|\btoken=|RemoteServiceException",
            preview, re.IGNORECASE)), "Предпросмотр содержит сырые данные или не показывает время сбоя"
        find("Открыть черновик на GitHub", "Open GitHub draft", "GitHub-та нобайды ашу")

    if not args.serial.startswith("emulator-") or adb("shell", "getprop", "ro.kernel.qemu").strip() != b"1":
        raise ValueError("Требуется отдельный одноразовый Android emulator")
    try:
        if adb("shell", "pm", "path", PACKAGE).strip():
            raise ValueError("Foliowake уже установлен. Для проверки требуется чистый эмулятор.")
    except subprocess.CalledProcessError as error:
        if error.returncode != 1 or error.output.strip():
            raise

    if args.narration_idle_start and adb("shell", "id", "-u").strip() != b"0":
        raise ValueError("Для проверки сервиса озвучки нужен adb root на одноразовом эмуляторе")

    def checked_manifest(path):
        manifest = json.loads(Path(str(path) + ".json").read_text())
        with path.open("rb") as apk:
            digest = hashlib.file_digest(apk, "sha256").hexdigest()
        if path.stat().st_size != manifest["size"] or digest != manifest["sha256"]:
            raise ValueError("Размер или SHA-256 APK не соответствует манифесту")
        return manifest

    def check_installed(manifest):
        installed = adb("shell", "dumpsys", "package", PACKAGE).decode()
        assert f"versionName={manifest['version']}\n" in installed
        assert re.search(rf"\bversionCode={int(manifest['version_code'])}\b", installed)
        assert not re.search(r"^\s*(?:pkgFlags|flags)=\[[^\]\n]*\bDEBUGGABLE\b", installed, re.MULTILINE)

    manifest = checked_manifest(args.apk)
    initial = checked_manifest(args.replacement_from) if args.replacement_from else manifest
    if args.replacement_from:
        assert initial["sha256"] != manifest["sha256"], "APK replacement requires distinct signed files"
        report["replacement_baseline_sha256"] = initial["sha256"]
        report["replacement_baseline_version"] = initial["version"]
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
        adb("install", str(args.replacement_from or args.apk), timeout=60)
        check_installed(initial)
        report["stage"] = "installed"
        with tempfile.TemporaryDirectory(prefix="foliowake-android-book-") as directory:
            fixture = Path(directory) / FIXTURE
            make_book(fixture)
            adb("shell", "mkdir", "-p", "/sdcard/Download")
            adb("push", str(fixture), f"/sdcard/Download/{FIXTURE}")
            other = Path(directory) / f"{SHELF_CONTROL}.txt"
            other.write_text("A separate book for the smart shelf.", encoding="utf-8")
            adb("push", str(other), f"/sdcard/Download/{other.name}")
            pdf = Path(__file__).resolve().parents[2] / "testdata" / PDF_FIXTURE
            adb("push", str(pdf), f"/sdcard/Download/{PDF_FIXTURE}")
        if args.direct_connection:
            report["stage"] = "direct_connection_local_book"
            launch()
            import_book(FIXTURE)
            tap("Начать чтение", "Start reading")
            find(MARKERS[0], part=True)
            tap("Следующая", "Next")
            find(MARKERS[1], part=True)
            tap("Вернуться в библиотеку", "Back to library")
            check_reconnect(args.reconnect_server, args.reconnect_profile, direct=True)
            report["direct_connection"] = True
            return
        if args.replacement_from:
            report["stage"] = "signed_apk_replacement"
            check_replacement(manifest)
            return
        launch()
        report["stage"] = "address_lifecycle" if args.address_lifecycle else "address_input"
        if args.address_lifecycle:
            check_native_address_lifecycle()
        else:
            check_native_address_input()
        if args.address_input_only:
            return
        if args.nearby_intent:
            report["stage"] = "nearby_external_intent"
            check_nearby_intent()
            report["nearby_external_intent"] = True
        if args.narration_idle_start:
            report["stage"] = "narration_idle_start"
            check_narration_idle_start(adb)
        import_book(FIXTURE)
        find(TITLE, class_name="android.widget.Image", part=True)
        tap("Начать чтение", "Start reading")
        find(MARKERS[0], part=True)
        adb("shell", "input", "keyevent", "KEYCODE_PAGE_DOWN")
        find(MARKERS[1], part=True)
        adb("shell", "input", "keyevent", "KEYCODE_PAGE_UP")
        find(MARKERS[0], part=True)
        tap("Следующая", "Next")
        find(MARKERS[1], part=True)
        report["stage"] = "reading"
        tap("Инструменты чтения", "Reading tools")
        tap("Поставить закладку", "Add bookmark")
        find("Закладка добавлена", "Bookmark added")
        tap("Вернуться в библиотеку", "Back to library")
        report["stage"] = "native_share_chooser"
        check_share_chooser()
        report["native_share_chooser"] = True
        report["stage"] = "offline_locale_matrix"
        check_offline_locales()
        report["offline_locales"] = ["en", "kk", "ru"]
        create_shelf(MANUAL_SHELF)
        tap("Библиотека", "Library", class_name="android.widget.Button")
        show_device_books()
        tap("Действия", "Actions", "Действия с книгой", "Book actions", class_name="android.widget.Button", book_title=TITLE)
        tap("Добавить на полку", "Add to shelf", class_name="android.view.MenuItem")
        tap("Добавить", "Add", class_name="android.widget.Button")
        find("Книги добавлены на полку", "Books added to your shelf")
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
        check_crash_preview()
        check_airplane_mode()
        report["stage"] = "restored_offline_and_previewed_crash"
        if args.reconnect_server:
            tap("Close", class_name="android.widget.Button")
            find("Catalog actions")
            report["stage"] = "paired_reconnect"
            check_reconnect(args.reconnect_server, args.reconnect_profile)
            report["paired_reconnect"] = True
    except Exception:
        for filename, command in (
            ("screenshot.png", ("exec-out", "screencap", "-p")),
            ("logcat.txt", ("logcat", "-d", "-t", "200", "AndroidRuntime:E", "ActivityManager:I", "*:S")),
            ("anr.txt", ("shell", "dumpsys", "activity", "lastanr")),
            ("anr-events.txt", ("logcat", "-b", "events", "-d", "-s", "am_anr")),
            ("activity-system.txt", ("logcat", "-b", "system", "-d", "-s", "ActivityManager")),
        ):
            try:
                (args.artifacts / filename).write_bytes(adb(*command))
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                pass
        raise


def main():
    parser = argparse.ArgumentParser(description="Офлайн-проверка подписанного APK Foliowake на одноразовом эмуляторе.")
    parser.add_argument("apk", type=Path)
    parser.add_argument("--adb", default="adb")
    parser.add_argument("--serial", required=True)
    parser.add_argument("--artifacts", type=Path, required=True)
    parser.add_argument("--replacement-from", type=Path, help="исходный подписанный APK с манифестом для проверки установки поверх")
    parser.add_argument("--address-input-only", action="store_true", help="проверить нативный ввод адреса на чистом эмуляторе")
    parser.add_argument("--address-lifecycle", action="store_true", help="проверить реальное уничтожение и восстановление Activity через новый корень задачи Android")
    parser.add_argument("--nearby-intent", action="store_true",
                        help="проверить системное открытие ссылки передачи книги в холодном и тёплом запуске")
    parser.add_argument("--narration-idle-start", action="store_true",
                        help="проверить остановку сервиса озвучки без активного плеера")
    parser.add_argument("--direct-connection", action="store_true", help="отдельный реальный ввод HTTPS-адреса и прямое подключение без приглашения")
    parser.add_argument("--reconnect-server", help="HTTPS-адрес отдельного тестового serve-mobile для восстановления связи")
    parser.add_argument("--reconnect-profile", type=Path, help="временный каталог профиля этого тестового сервера")
    args = parser.parse_args()
    if args.replacement_from and (args.address_input_only or args.address_lifecycle or args.reconnect_server or args.narration_idle_start):
        parser.error("--replacement-from runs a separate offline replacement check")
    if args.address_lifecycle and not args.address_input_only:
        parser.error("--address-lifecycle requires --address-input-only on a disposable emulator")
    if args.direct_connection and not (args.reconnect_server and args.reconnect_profile):
        parser.error("--direct-connection requires the isolated temporary reconnect server and profile")
    if bool(args.reconnect_server) != bool(args.reconnect_profile):
        parser.error("--reconnect-server and --reconnect-profile must be provided together")
    args.artifacts.mkdir(parents=True, exist_ok=True)
    report = {"result": "FAIL", "stage": "preflight"}
    try:
        run_smoke(args, report)
        report["result"] = "PASS"
    finally:
        summary = json.dumps(report, ensure_ascii=False, indent=2) + "\n"
        (args.artifacts / "result.json").write_text(summary, encoding="utf-8")
        print(summary, end="")


if __name__ == "__main__":
    main()
