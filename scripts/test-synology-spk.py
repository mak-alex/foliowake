#!/usr/bin/env python3
from hashlib import md5
from io import BytesIO
from pathlib import Path
import tarfile
from tempfile import TemporaryDirectory
import unittest

from synology_spk import LIFECYCLE_SCRIPTS, package_name, revision, validate


def add(archive, name, data, mode=0o644):
    member = tarfile.TarInfo(name)
    member.size = len(data)
    member.mode = mode
    archive.addfile(member, BytesIO(data))


def fixture(path, *, arch="v1000", version="0.3.5-1003005", machine=b"\x3e\x00",
            wrong_digest=False, skip_hook=False, bad_path=None, privilege=b'{"defaults":{"run-as":"package"}}'):
    stream = BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as inner:
        add(inner, "bin/foliowake", b"\x7fELF\x02\x01\x01" + b"\0" * 11 + machine + b"\0" * 44, 0o755)
        if bad_path:
            add(inner, bad_path, b"archive path")
    payload = stream.getvalue()
    checksum = "0" * 32 if wrong_digest else md5(payload, usedforsecurity=False).hexdigest()
    info = f'package="Foliowake"\narch="{arch}"\nversion="{version}"\nchecksum="{checksum}"\n'.encode()
    with tarfile.open(path, mode="w:") as outer:
        add(outer, "INFO", info)
        add(outer, "package.tgz", payload)
        add(outer, "conf/privilege", privilege)
        add(outer, "PACKAGE_ICON.PNG", b"icon")
        add(outer, "PACKAGE_ICON_256.PNG", b"icon")
        for hook in LIFECYCLE_SCRIPTS:
            if not skip_hook or hook != "scripts/preupgrade":
                add(outer, hook, b"#!/bin/sh\nexit 0\n", 0o755)


class SynologyPackageTest(unittest.TestCase):
    def test_release_revisions_are_monotonic(self):
        versions = ["0.3.5", "0.3.6", "0.3.99", "0.4.0", "1.0.0"]
        self.assertEqual(package_name("0.3.5"), "foliowake-0.3.5-1003005-dsm7-v1000.spk")
        self.assertGreater(revision(versions[0]), 3008)
        numbers = list(map(revision, versions))
        self.assertEqual(numbers, sorted(set(numbers)))
        for invalid in ("v0.3.5", "0.3.05", "0.3.5-beta", "999.0.0"):
            with self.subTest(version=invalid), self.assertRaises(ValueError):
                revision(invalid)

    def test_archive_members_and_metadata(self):
        version = "0.3.5"
        with TemporaryDirectory() as temporary:
            path = Path(temporary, package_name(version))
            fixture(path)
            validate(version, path)
            errors = [
                ({"arch": "armv8"}, "архитектура"),
                ({"version": "0.3.4-1003004"}, "Версия в INFO"),
                ({"wrong_digest": True}, "Контрольная сумма"),
                ({"skip_hook": True}, "scripts/preupgrade"),
                ({"machine": b"\xb7\x00"}, "x86-64"),
                ({"bad_path": "../outside"}, "Недопустимая запись"),
                ({"bad_path": "bin//foliowake"}, "Недопустимая запись"),
                ({"privilege": b'{"defaults":{"run-as":"root"}}'}, "отдельного пользователя"),
            ]
            for options, message in errors:
                with self.subTest(options=options):
                    fixture(path, **options)
                    with self.assertRaisesRegex(ValueError, message):
                        validate(version, path)
            with self.assertRaisesRegex(ValueError, "Имя SPK"):
                validate("0.3.6", path)


if __name__ == "__main__":
    unittest.main()
