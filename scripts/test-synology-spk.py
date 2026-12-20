#!/usr/bin/env python3
from contextlib import closing
from hashlib import md5, sha256
from io import BytesIO
from os import environ
from pathlib import Path
import runpy
import sqlite3
import subprocess
import sys
import tarfile
from tempfile import TemporaryDirectory
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from synology_spk import LIFECYCLE_SCRIPTS, package_name, revision, validate


def add(archive, name, data, mode=0o644):
    member = tarfile.TarInfo(name)
    member.size = len(data)
    member.mode = mode
    archive.addfile(member, BytesIO(data))


def fixture(path, *, arch="v1000", version="0.3.5-1003005", machine=b"\x3e\x00",
            wrong_digest=False, skip_hook=False, skip_worker=False, skip_installer=False, bad_path=None, privilege=b'{"defaults":{"run-as":"package"}}'):
    stream = BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as inner:
        add(inner, "bin/foliowake", b"\x7fELF\x02\x01\x01" + b"\0" * 11 + machine + b"\0" * 44, 0o755)
        if not skip_installer:
            add(inner, "scripts/install-shtorm.py", b"installer")
        if not skip_worker:
            add(inner, "narration/shtorm.py", b"worker")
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

    def test_install_and_upgrade_keep_explicit_lan_choice(self):
        hook = Path(__file__).resolve().parent.parent / "packaging/synology/scripts/postinst"
        with TemporaryDirectory() as temporary:
            state = Path(temporary)
            env = {**environ, "SYNOPKG_PKGVAR": temporary, "SYNOPKG_TEMP_LOGFILE": str(state / "error")}
            flag = state / "lan-web"

            def install(value="", address=""):
                settings = dict(env, foliowake_lan_web=value, foliowake_bind=address)
                return subprocess.run(["sh", hook], env=settings, check=False).returncode

            self.assertNotEqual(install("on"), 0)
            self.assertEqual(install("on", "192.168.1.20"), 0)
            self.assertTrue(flag.is_file())
            self.assertEqual(install(), 0)
            self.assertTrue(flag.is_file())
            self.assertNotEqual(install("unknown"), 0)
            self.assertTrue(flag.is_file())
            self.assertEqual(install("off"), 0)
            self.assertFalse(flag.exists())
            self.assertEqual((state / "bind").read_text().strip(), "192.168.1.20")

    @unittest.skipUnless(sys.platform == "linux", "команды DSM используют Linux flock и sync")
    def test_preupgrade_captures_catalog_wal_and_package_settings(self):
        import fcntl

        hook = Path(__file__).resolve().parent.parent / "packaging/synology/scripts/preupgrade"
        with TemporaryDirectory() as temporary:
            state = Path(temporary) / "package var"
            profile = state / "profile"
            profile.mkdir(parents=True)
            database = profile / "catalog.sqlite"
            error = state / "error"
            env = {**environ, "SYNOPKG_PKGVAR": str(state), "SYNOPKG_TEMP_LOGFILE": str(error),
                   "SYNOPKG_OLD_PKGVER": "0.3.4-3013", "SYNOPKG_PKGVER": "0.3.5-1003005"}
            backups = state / "upgrade-backups"

            def run():
                return subprocess.run(["sh", hook], env=env, check=False).returncode

            self.assertEqual(run(), 0)
            self.assertFalse(backups.exists())
            (state / "bind").write_text("192.168.1.20\n")
            (state / "lan-web").touch()
            self.assertEqual(run(), 0)
            configured, = backups.iterdir()
            with tarfile.open(configured) as archive:
                self.assertEqual(set(archive.getnames()), {"bind", "lan-web"})
            self.assertFalse((profile / "instance.lock").exists())
            configured.unlink()
            (state / "pending-folders").write_text("/volume3/Books\n")
            (state / "scan-on-start").touch()
            (profile / "settings.json").write_text('{"test":"original"}')
            (profile / ".mobile-tls-key").write_text("temporary identity")
            (profile / "imports").mkdir()
            (profile / "imports" / "fixture.txt").write_text("contents are outside the snapshot")
            with closing(sqlite3.connect(database)) as source, (profile / "instance.lock").open("wb") as lock:
                source.execute("PRAGMA journal_mode=WAL")
                source.execute("CREATE TABLE progress (page INT)")
                source.execute("INSERT INTO progress VALUES (17)")
                source.commit()
                wal = profile / "catalog.sqlite-wal"
                self.assertGreater(wal.stat().st_size, 0)
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                self.assertNotEqual(run(), 0)
                self.assertIn("занят", error.read_text())
                self.assertEqual(list(backups.iterdir()), [])
                fcntl.flock(lock, fcntl.LOCK_UN)

                original = database.read_bytes(), wal.read_bytes()
                self.assertEqual(run(), 0)
                self.assertEqual((database.read_bytes(), wal.read_bytes()), original)
                saved, = backups.iterdir()
                self.assertTrue(saved.name.startswith("upgrade-0.3.4-3013-0.3.5-1003005."))
                self.assertEqual(saved.stat().st_mode & 0o777, 0o600)
                source.execute("UPDATE progress SET page = 72")
                source.commit()
                with tarfile.open(saved) as archive:
                    self.assertEqual(set(archive.getnames()), {
                        "profile/catalog.sqlite", "profile/catalog.sqlite-wal", "profile/settings.json",
                        "profile/.mobile-tls-key", "bind", "lan-web", "pending-folders", "scan-on-start",
                    })
                    restored = Path(temporary) / "restored"
                    archive.extractall(restored, filter="data")
                with closing(sqlite3.connect(restored / "profile/catalog.sqlite")) as recovered:
                    self.assertEqual(recovered.execute("SELECT page FROM progress").fetchone(), (17,))
                self.assertEqual((restored / "bind").read_text(), "192.168.1.20\n")

                broken_tools = Path(temporary) / "bin"
                broken_tools.mkdir()
                broken_tar = broken_tools / "tar"
                broken_tar.write_text('#!/bin/sh\nprintf partial > "$2"\nexit 1\n')
                broken_tar.chmod(0o700)
                env["PATH"] = str(broken_tools) + ":" + environ["PATH"]
                self.assertNotEqual(run(), 0)
                self.assertEqual(list(backups.iterdir()), [saved])
                broken_tar.unlink()

                broken_sync = broken_tools / "sync"
                broken_sync.write_text('#!/bin/sh\n[ ! -d "$1" ]\n')
                broken_sync.chmod(0o700)
                self.assertNotEqual(run(), 0)
                self.assertEqual(list(backups.iterdir()), [saved])
                env["PATH"] = environ["PATH"]

                (state / "tls").symlink_to(Path(temporary), target_is_directory=True)
                (Path(temporary) / "privkey.pem").write_text("external certificate key")
                self.assertEqual(run(), 0)
                second, = set(backups.iterdir()) - {saved}
                with tarfile.open(second) as archive:
                    self.assertNotIn("tls/privkey.pem", archive.getnames())

                (profile / "settings.json").unlink()
                (profile / "settings.json").symlink_to(restored / "profile/settings.json")
                self.assertNotEqual(run(), 0)
                self.assertEqual(set(backups.iterdir()), {saved, second})

    def test_shtorm_runtime_dependency_versions(self):
        requirements = runpy.run_path(str(Path(__file__).with_name("install-shtorm.py")))["runtime_requirements"]
        for minor, linux, windows_arm in (
            (9, "2.0.2", "2.0.2"), (10, "2.2.6", "2.2.6"), (11, "2.2.6", "2.3.5"),
            (12, "2.2.6", "2.3.5"), (13, "2.2.6", "2.3.5"), (14, "2.5.5", "2.5.5"), (15, "2.5.5", "2.5.5"),
        ):
            for platform, numpy in (("linux-x86_64", linux), ("win-arm64", windows_arm), ("macosx-11.0-arm64", linux)):
                with self.subTest(minor=minor, platform=platform):
                    self.assertEqual(requirements((3, minor), platform), {
                        "ptts": "0.8.4", "num2words": "0.5.14", "numpy": numpy, "docopt": "0.6.2",
                    })

    @unittest.skipIf(sys.platform == "win32", "DSM uses the Unix venv layout")
    def test_shtorm_runtime_keeps_working_env_and_uses_new_linked_env_on_failure(self):
        script = Path(__file__).with_name("install-shtorm.py")
        install_runtime = runpy.run_path(str(script))["install_runtime"]
        with TemporaryDirectory() as temporary, patch("sys.version_info", (3, 9)):
            assets = Path(temporary)
            old = assets / "shtorm-runtime-ptts-0.8.4-num2words-0.5.14" / "bin/python"
            old.parent.mkdir(parents=True)
            old.write_bytes(b"previous runtime")
            with patch("subprocess.run", return_value=SimpleNamespace(returncode=0)) as run, patch("venv.EnvBuilder") as builder:
                self.assertEqual(install_runtime(assets), old)
                builder.assert_not_called()
                probe = run.call_args.args[0][-1]
                self.assertIn("'numpy': '2.0.2'", probe)
                self.assertIn("'docopt': '0.6.2'", probe)
            for failure in (OSError("broken copied interpreter"), SimpleNamespace(returncode=1)):
                with self.subTest(failure=failure), patch("subprocess.run", side_effect=[
                    failure, SimpleNamespace(returncode=0), SimpleNamespace(returncode=0)
                ]) as run, patch("venv.EnvBuilder") as builder:
                    linked = assets / "shtorm-runtime-ptts-0.8.4-num2words-0.5.14-numpy-2.0.2-docopt-0.6.2-py3.9-links" / "bin/python"
                    self.assertEqual(install_runtime(assets), linked)
                    builder.assert_called_once_with(symlinks=True, with_pip=False)
                    builder.return_value.create.assert_called_once_with(linked.parent.parent)
                    run.assert_any_call([linked, "-Im", "ensurepip", "--upgrade", "--default-pip"],
                                        check=True, stdout=sys.stderr)
                    run.assert_any_call([linked, "-m", "pip", "install", "--disable-pip-version-check", "--force-reinstall",
                                         "ptts==0.8.4", "num2words==0.5.14", "numpy==2.0.2", "docopt==0.6.2"],
                                        check=True, stdout=sys.stderr)
            self.assertEqual(old.read_bytes(), b"previous runtime")

    @unittest.skipIf(sys.platform == "win32", "DSM uses the Unix venv layout")
    def test_shtorm_runtime_retry_does_not_reinstall_in_published_pinned_venv(self):
        install_runtime = runpy.run_path(str(Path(__file__).with_name("install-shtorm.py")))["install_runtime"]
        with TemporaryDirectory() as temporary, patch("sys.version_info", (3, 9)):
            assets = Path(temporary)
            pinned = assets / "shtorm-runtime-ptts-0.8.4-num2words-0.5.14-numpy-2.0.2-docopt-0.6.2-py3.9-links"
            published = pinned / "bin/python"
            published.parent.mkdir(parents=True)
            published.write_bytes(b"published voice runtime")
            with patch("subprocess.run", side_effect=[SimpleNamespace(returncode=1),
                       SimpleNamespace(returncode=0), subprocess.CalledProcessError(1, "pip")]), \
                    patch("venv.EnvBuilder") as builder, self.assertRaises(subprocess.CalledProcessError):
                install_runtime(assets)
            fresh = builder.return_value.create.call_args.args[0]
            self.assertNotEqual(fresh, pinned)
            self.assertFalse(fresh.exists())
            self.assertEqual(published.read_bytes(), b"published voice runtime")
            sibling = pinned.with_name(pinned.name + "-verified") / "bin/python"
            sibling.parent.mkdir(parents=True)
            sibling.write_bytes(b"working replacement")
            with patch("subprocess.run", side_effect=[SimpleNamespace(returncode=1),
                       SimpleNamespace(returncode=0)]), patch("venv.EnvBuilder") as builder:
                self.assertEqual(install_runtime(assets), sibling)
                builder.assert_not_called()

    def test_shtorm_installer_streams_model_hash(self):
        script = Path(__file__).with_name("install-shtorm.py")
        digest = runpy.run_path(str(script))["sha256"]
        data = bytes(range(251)) * 9000
        with TemporaryDirectory() as temporary:
            model = Path(temporary, "model.gguf")
            model.write_bytes(data)
            self.assertEqual(digest(model), sha256(data).hexdigest())

    def test_shtorm_download_replaces_interrupted_staging_only_after_hash_check(self):
        script = Path(__file__).with_name("install-shtorm.py")
        download = runpy.run_path(str(script))["download"]
        with TemporaryDirectory() as temporary:
            path = Path(temporary, "model.q8.gguf")
            pending = path.with_name("." + path.name + ".partial")
            path.write_bytes(b"previous")
            pending.write_bytes(b"interrupted download")
            with patch("urllib.request.urlopen", return_value=BytesIO(b"wrong")):
                with self.assertRaises(ValueError):
                    download("https://example.test/model", path, sha256(b"verified").hexdigest())
            self.assertEqual(path.read_bytes(), b"previous")
            self.assertFalse(pending.exists())
            with patch("urllib.request.urlopen", return_value=BytesIO(b"verified")):
                download("https://example.test/model", path, sha256(b"verified").hexdigest())
            self.assertEqual(path.read_bytes(), b"verified")
            self.assertFalse(pending.exists())

    def test_shtorm_checks_disk_space_before_runtime_and_again_before_download(self):
        script = Path(__file__).with_name("install-shtorm.py")
        install = runpy.run_path(str(script))["install"]
        globals = install.__globals__
        self.assertEqual(sum(globals["ASSET_SIZES"].values()), 238897008)
        with TemporaryDirectory() as temporary:
            assets, providers = Path(temporary, "assets"), Path(temporary, "providers")
            assets.mkdir()
            events, runtime, downloads = [], [], []
            def disk(free):
                return SimpleNamespace(free=free)
            replacements = {"install_runtime": lambda _: runtime.append(True), "download": lambda *args, **kwargs: downloads.append(args)}
            with patch.dict(globals, replacements), patch("shutil.disk_usage", return_value=disk(100)):
                with self.assertRaises(globals["InsufficientSpace"]):
                    install(assets, providers, ["slow"], lambda *args: events.append(args))
            self.assertEqual(runtime, [])
            self.assertEqual(events[-1], ("space", 100, 238897008))
            with patch.dict(globals, replacements), patch("shutil.disk_usage", side_effect=[disk(238897008), disk(100)]):
                with self.assertRaises(globals["InsufficientSpace"]):
                    install(assets, providers, ["slow"], lambda *args: events.append(args))
            self.assertEqual(runtime, [True])
            self.assertEqual(downloads, [])
            self.assertEqual(events[-1], ("space", 100, 238897008))
            self.assertFalse(providers.exists())

    def test_shtorm_installer_selects_one_model_and_keeps_manifest_on_failure(self):
        script = Path(__file__).with_name("install-shtorm.py")
        install = runpy.run_path(str(script))["install"]
        with TemporaryDirectory() as temporary:
            assets = Path(temporary, "assets")
            assets.mkdir()
            providers = Path(temporary, "profile", "narration", "providers")
            providers.mkdir(parents=True)
            manifest = providers / "shtorm-fast-q8.json"
            manifest.write_bytes(b"previous manifest")
            downloads = []
            events = []
            def download(url, target, checksum, progress=None):
                downloads.append(target)
            def verify_failure(*args):
                raise RuntimeError("test failure")
            replacements = {"install_runtime": lambda _: Path(sys.executable), "download": download,
                            "verify": verify_failure}
            with patch.dict(install.__globals__, replacements):
                with self.assertRaises(RuntimeError):
                    install(assets, providers, ["fast"], lambda *args: events.append(args))
            self.assertEqual(manifest.read_bytes(), b"previous manifest")
            self.assertTrue(any("shtorm-fast-q8" in path.parts for path in downloads))
            self.assertFalse(any("shtorm-slow-q8" in path.parts for path in downloads))
            self.assertEqual([event[0] for event in events], ["space", "runtime", "space", "verify"])
            replacements["verify"] = lambda *args: None
            with patch.dict(install.__globals__, replacements):
                install(assets, providers, ["fast"], lambda *args: events.append(args))
            self.assertIn(b"shtorm-fast-q8", manifest.read_bytes())
            self.assertEqual([path.name for path in providers.iterdir()], ["shtorm-fast-q8.json"])
            self.assertEqual(events[-1][0], "done")

    def test_shtorm_cli_defaults_to_both_models_and_locks_shared_runtime(self):
        script = Path(__file__).with_name("install-shtorm.py")
        main = runpy.run_path(str(script))["main"]
        with TemporaryDirectory() as temporary:
            profile, assets = Path(temporary, "profile"), Path(temporary, "assets")
            calls = []
            stub = lambda _assets, _providers, modes, _progress: calls.append(modes)
            with patch.dict(main.__globals__, {"install": stub}), patch.object(sys, "argv",
                    [str(script), str(profile), "--assets", str(assets)]):
                main()
            self.assertEqual(calls, [["slow", "fast"]])
            with patch.dict(main.__globals__, {"install": stub}), patch.object(sys, "argv",
                    [str(script), str(profile), "--assets", str(assets), "--model", "fast"]):
                main()
            self.assertEqual(calls[-1], ["fast"])
            if sys.platform != "win32":
                lock = main.__globals__["installation_lock"]
                with lock(assets):
                    with self.assertRaises(BlockingIOError):
                        with lock(assets):
                            self.fail("одновременная установка разрешена")

    def test_archive_members_and_metadata(self):
        version = "0.3.5"
        with TemporaryDirectory() as temporary:
            path = Path(temporary, package_name(version))
            fixture(path)
            validate(version, path, require_narration=True)
            fixture(path, skip_installer=True, skip_worker=True)
            validate(version, path)
            errors = [
                ({"arch": "armv8"}, "архитектура"),
                ({"version": "0.3.4-1003004"}, "Версия в INFO"),
                ({"wrong_digest": True}, "Контрольная сумма"),
                ({"skip_hook": True}, "scripts/preupgrade"),
                ({"skip_installer": True}, "scripts/install-shtorm.py"),
                ({"skip_worker": True}, "narration/shtorm.py"),
                ({"machine": b"\xb7\x00"}, "x86-64"),
                ({"bad_path": "../outside"}, "Недопустимая запись"),
                ({"bad_path": "bin//foliowake"}, "Недопустимая запись"),
                ({"privilege": b'{"defaults":{"run-as":"root"}}'}, "отдельного пользователя"),
            ]
            for options, message in errors:
                with self.subTest(options=options):
                    fixture(path, **options)
                    with self.assertRaisesRegex(ValueError, message):
                        validate(version, path, require_narration=True)
            with self.assertRaisesRegex(ValueError, "Имя SPK"):
                validate("0.3.6", path)


if __name__ == "__main__":
    unittest.main()
