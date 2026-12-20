"""Test the released portable updater with an isolated native reading profile."""

import hashlib
import json
from pathlib import Path
import platform
import shutil
import subprocess
import sys
import tempfile

from test_desktop import (
    BOOK_TEXT, BOOK_TITLE, NOTE_TEXT, OPDS_BOOK, OPDS_TITLE,
    linux_driver, macos_driver, run_cli, run_desktop, test_native_opds,
)


def test_published_update(baseline, expected):
    system = platform.system()
    driver = macos_driver() if system == "Darwin" else linux_driver
    desktop_path = "Foliowake.app/Contents/MacOS/Foliowake" if system == "Darwin" else "foliowake-desktop"
    with tempfile.TemporaryDirectory(prefix="foliowake-published-desktop-") as directory:
        stage = Path(directory)
        install = stage / baseline.name
        shutil.copytree(baseline, install, symlinks=True)
        cli = install / "foliowake"
        desktop = install / desktop_path
        old_version = run_cli(cli, "version").strip()
        assert old_version != f"Foliowake {expected}", "Baseline is already the target release."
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
        test_native_opds(cli, desktop, stage, profile, driver, system)
        before = json.loads(run_cli(cli, "export-notes", "--data", profile))
        bookmark = next(note for note in before if note["kind"] == "bookmark" and note["book_title"] == OPDS_TITLE)
        assert bookmark["position"]["content_id"] == "sha256:" + hashlib.sha256(OPDS_BOOK).hexdigest()
        if system == "Linux":
            assert any(note["kind"] == "note" and note["text"] == NOTE_TEXT for note in before)

        update = subprocess.run([cli, "check-update", "--install", "--data", profile],
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=480)
        print(update.stdout, flush=True)
        update.check_returncode()
        assert run_cli(cli, "version").strip() == f"Foliowake {expected}"
        recovery_profiles = list(stage.glob(".foliowake-update-*/recovery-profile"))
        assert len(recovery_profiles) == 1, recovery_profiles
        recovery = recovery_profiles[0]
        prior_cli = recovery.parent / "previous-install" / "foliowake"
        assert run_cli(prior_cli, "version").strip() == old_version
        assert json.loads(run_cli(cli, "export-notes", "--data", profile)) == before
        assert json.loads(run_cli(cli, "export-notes", "--data", recovery)) == before
        run_desktop(desktop, profile, stage / "updated.log", lambda pid, _: driver(pid, False, reopen_opds=True),
                    "--book-id", bookmark["book_id"])
        assert json.loads(run_cli(cli, "export-notes", "--data", profile)) == before
        assert book.read_bytes() == original
        run_cli(cli, "verify", "--data", profile)
        print(f"Published native upgrade PASS ({system}): {old_version} → Foliowake {expected}; "
              "same annotations, recovery snapshot, cold OPDS reader without source.")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: test_published_update.py BASELINE_PACKAGE_DIR EXPECTED_VERSION")
    test_published_update(Path(sys.argv[1]).resolve(), sys.argv[2])
