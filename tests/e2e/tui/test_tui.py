import errno
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
import unittest


class Terminal:
    def __init__(self, binary, profile, locale="C.UTF-8"):
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.environ.update(TERM="xterm-256color", LC_ALL=locale)
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 28, 100, 0, 0))
            os.execl(binary, binary, "tui", "--data", str(profile))
        self.output = b""

    def __enter__(self):
        return self

    def __exit__(self, *_):
        if self.pid is not None:
            try:
                os.kill(self.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            os.waitpid(self.pid, 0)
        os.close(self.fd)

    def read(self):
        if select.select([self.fd], [], [], 0.05)[0]:
            try:
                self.output += os.read(self.fd, 65536)
            except OSError as error:
                if error.errno != errno.EIO:
                    raise

    def wait_for(self, phrase):
        token = phrase.encode()
        deadline = time.monotonic() + 5
        while token not in self.output and time.monotonic() < deadline:
            self.read()
        if token not in self.output:
            raise AssertionError(f"Не появилось {phrase!r}. Вывод PTY: {self.output[-2000:]!r}")
        self.output = self.output.split(token, 1)[1]

    def send(self, data):
        os.write(self.fd, data)

    def paste(self, text):
        self.send(b"\x1b[200~" + text.encode() + b"\x1b[201~")

    def finish(self):
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            self.read()
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.pid = None
                self.read()
                return os.waitstatus_to_exitcode(status)
        raise AssertionError(f"Процесс TUI не завершился. Вывод PTY: {self.output[-2000:]!r}")


class TUITests(unittest.TestCase):
    def cli(self, command, profile, *args):
        output = subprocess.run(
            [BINARY, command, "--data", str(profile), *args],
            check=True,
            capture_output=True,
            timeout=10,
        )
        return json.loads(output.stdout)

    def prepare(self, directory):
        root = Path(directory)
        book = root / "TestAuditBook.txt"
        book.write_text("\n\n".join(f"Marker {index:03} A passage to remember." for index in range(100)), encoding="utf-8")
        profile = root / "data"
        self.cli("import", profile, "--path", str(book), "--id", "txt")
        return profile

    def open_book(self, terminal):
        terminal.wait_for("TestAuditBook")
        terminal.send(b"\r")
        terminal.wait_for("Marker 000")

    def test_update_command_uses_terminal_or_saved_language(self):
        for preference, command, confirmation in (
            ("system", "Foliowake жаңартуларын тексеру", "Foliowake қолданбасын жабу керек пе?"),
            ("en", "Check for Foliowake updates", "Exit Foliowake?"),
            ("ru", "Проверить обновления Foliowake", "Завершить работу?"),
        ):
            with self.subTest(preference=preference), tempfile.TemporaryDirectory() as directory:
                profile = self.prepare(directory)
                settings = profile / "settings.json"
                config = json.loads(settings.read_text())
                config["appearance"]["language"] = preference
                settings.write_text(json.dumps(config))
                with Terminal(BINARY, profile, locale="kk_KZ.UTF-8") as terminal:
                    terminal.wait_for("TestAuditBook")
                    terminal.send(b"\x0b")
                    terminal.wait_for(command)
                    terminal.send(b"\x11")
                    terminal.wait_for(confirmation)
                    terminal.send(b"y")
                    self.assertEqual(terminal.finish(), 0)

    def test_terminal_book_count_plural_uses_interface_language(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            books = root / "books"
            books.mkdir()
            profile = root / "data"
            for i in range(21):
                (books / f"LocaleBook{i:02}.txt").write_text(f"Unique passage number {i}.\n", encoding="utf-8")
            self.cli("import", profile, "--path", str(books), "--id", "locale")
            for locale, expected in (
                ("ru_RU.UTF-8", "21 книга"),
                ("en_US.UTF-8", "21 books"),
                ("kk_KZ.UTF-8", "21 кітап"),
            ):
                with self.subTest(locale=locale), Terminal(BINARY, profile, locale=locale) as terminal:
                    terminal.wait_for(expected)
                    terminal.send(b"\x11")
                    self.assertEqual(terminal.finish(), 0)

    def test_cli_settings_validation_uses_terminal_language(self):
        for locale, expected in (
            ("ru_RU.UTF-8", "размер шрифта: 12–48"),
            ("en_US.UTF-8", "Font size: 12–48"),
            ("kk_KZ.UTF-8", "Қаріп өлшемі: 12–48"),
        ):
            with self.subTest(locale=locale), tempfile.TemporaryDirectory() as directory:
                profile = self.prepare(directory)
                settings_path = profile / "settings.json"
                settings = json.loads(settings_path.read_text())
                settings["reader"]["font_size"] = 100
                invalid = json.dumps(settings)
                settings_path.write_text(invalid)
                result = subprocess.run(
                    [BINARY, "list", "--data", str(profile)],
                    capture_output=True, timeout=10, env={**os.environ, "LC_ALL": locale},
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stderr.decode().strip(), "Foliowake: " + expected)
                self.assertEqual(settings_path.read_text(), invalid)

    def test_position_survives_external_shutdown_signals(self):
        for signum in (signal.SIGTERM, signal.SIGINT):
            with self.subTest(signum=signum.name), tempfile.TemporaryDirectory() as directory:
                profile = self.prepare(directory)
                with Terminal(BINARY, profile) as terminal:
                    self.open_book(terminal)
                    terminal.send(b"\x1b[6~")
                    terminal.wait_for("Marker 009")
                    os.kill(terminal.pid, signum)
                    exit_code = terminal.finish()
                    self.assertIn(b"\x1b[?1049l", terminal.output)
                position = self.cli("list", profile)["items"][0]["state"]["position"]
                self.assertEqual(position.get("quote"), "Marker 009 A passage to remember.")
                self.assertTrue(position.get("content_id"))
                self.assertEqual(exit_code, 0)

    def test_bracketed_paste_does_not_open_a_note_editor(self):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.prepare(directory)
            with Terminal(BINARY, profile) as terminal:
                self.open_book(terminal)
                terminal.paste("n")
                terminal.send(b"b")
                terminal.wait_for("Закладка сохранена")
                terminal.send(b"\x11")
                self.assertEqual(terminal.finish(), 0)
            self.assertEqual(self.cli("export-notes", profile)[0]["kind"], "bookmark")

    def test_bracketed_paste_preserves_unicode_and_line_breaks(self):
        with tempfile.TemporaryDirectory() as directory:
            profile = self.prepare(directory)
            with Terminal(BINARY, profile) as terminal:
                self.open_book(terminal)
                terminal.send(b"n")
                terminal.wait_for("Новая заметка")
                terminal.paste("Привет café 中\nВторая строка\r\nТретья строка\rПоследняя строка")
                terminal.send(b"\x13")
                terminal.wait_for("Заметка сохранена")
                terminal.send(b"\x11")
                self.assertEqual(terminal.finish(), 0)
            self.assertEqual(
                self.cli("export-notes", profile)[0]["text"],
                "Привет café 中\nВторая строка\nТретья строка\nПоследняя строка",
            )

    def test_monochrome_focus_and_selection_open_the_second_book(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            profile = root / "data"
            profile.mkdir()
            (profile / "settings.json").write_text('{"appearance":{"theme":"monochrome"}}', encoding="utf-8")
            books = root / "books"
            books.mkdir()
            (books / "AuditFirst.txt").write_text("First book passage.", encoding="utf-8")
            (books / "AuditSecond.txt").write_text("SecondMonochromePassage.", encoding="utf-8")
            self.cli("import", profile, "--path", str(books), "--id", "mono")
            with Terminal(BINARY, profile) as terminal:
                terminal.wait_for("\x1b[7m")
                terminal.wait_for("AuditSecond")
                terminal.send(b"\t")
                terminal.wait_for("Разделы")
                terminal.send(b"\x1b[Z\x1bOB\r")
                terminal.wait_for("SecondMonochromePassage.")
                terminal.send(b"\x11")
                self.assertEqual(terminal.finish(), 0)

    def test_text_encoding_can_be_previewed_and_saved_for_one_book(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            profile = root / "data"
            profile.mkdir()
            (profile / "settings.json").write_text('{"reader":{"text_encoding":"utf-8"}}', encoding="utf-8")
            book = root / "EncodingAuditBook.txt"
            passage = "Кириллица из файла Windows-1251."
            book.write_text(passage, encoding="cp1251")
            self.cli("import", profile, "--path", str(book), "--id", "encoding")
            with Terminal(BINARY, profile) as terminal:
                terminal.wait_for("EncodingAuditBook")
                terminal.send(b"\r")
                terminal.wait_for("некорректный UTF-8")
                terminal.send(b"K")
                terminal.wait_for("Кодировка TXT")
                terminal.send(3 * b"\x1bOC" + b"\x10")
                terminal.wait_for("Предпросмотр кодировки")
                terminal.wait_for(passage)
                terminal.send(b"\x1b")
                terminal.wait_for("Кодировка TXT")
                terminal.send(b"\x13")
                terminal.wait_for("Кодировка TXT сохранена")
                terminal.send(b"\r")
                terminal.wait_for(passage)
                terminal.send(b"\x11")
                self.assertEqual(terminal.finish(), 0)
            self.assertEqual(self.cli("list", profile)["items"][0]["text_encoding"], "windows-1251")


if __name__ == "__main__":
    BINARY = str(Path(sys.argv.pop(1)).resolve(strict=True))
    unittest.main(verbosity=2)
