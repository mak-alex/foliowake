import json
import sys
from pathlib import Path

from test_tui import Terminal


binary, profile, title, passage, note_title, replacement, exported = sys.argv[1:]
with Terminal(binary, profile) as terminal:
    terminal.wait_for(title)
    terminal.send(b"\r")
    terminal.wait_for(passage)

    terminal.send(b"\x1bOS")
    terminal.wait_for(note_title)
    terminal.send(b"e")
    terminal.wait_for("Редактировать заметку")
    terminal.send(b"\x01")
    terminal.paste(replacement)
    terminal.send(b"\x13")
    terminal.wait_for("Заметка сохранена")

    terminal.send(b"x")
    terminal.wait_for("Экспорт заметок и закладок")
    terminal.send(b"\x01")
    terminal.paste(exported)
    terminal.send(b"\x13")
    terminal.wait_for("Экспортировано 1 записей")

    terminal.send(b"\x11")
    assert terminal.finish() == 0

notes = json.loads(Path(exported).read_text(encoding="utf-8"))
assert len(notes) == 1
print(json.dumps(notes[0], ensure_ascii=False))
