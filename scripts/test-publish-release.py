#!/usr/bin/env python3
import hashlib
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("publish_release", Path(__file__).with_name("publish-release.py"))
publisher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(publisher)


class PublishReleaseTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.notes = Path(temporary.name, "changes.md")
        self.notes.write_text("- Проверка публикации\n", encoding="utf-8")
        self.directory = Path(temporary.name, "assets")
        self.directory.mkdir()
        for target in publisher.TARGETS:
            (self.directory / f"foliowake-1.2.3-{target}.zip").write_bytes(target.encode())
        for name in ("foliowake-1.2.3-android.apk", "foliowake-1.2.3-android.apk.json", "SHA256SUMS"):
            (self.directory / name).write_bytes(name.encode())
        self.release = None
        self.writes = []
        self.corrupt_digest = False
        self.release_id = "repos/test-own/foliowake/releases/123"
        gh = patch.object(publisher, "github", self.github)
        gh.start()
        self.addCleanup(gh.stop)

    def github(self, *args):
        if args[:3] == ("api", "--paginate", "--slurp"):
            return json.dumps([[self.release]] if self.release else [[]])
        if args[:2] == ("release", "create"):
            self.writes.append("create")
            self.assertIsNone(self.release)
            self.assertIn("--verify-tag", args)
            self.assertIn("--draft", args)
            self.release = {"tag_name": "v1.2.3", "id": 123, "draft": True, "prerelease": False, "assets": []}
            return ""
        if args[:2] == ("release", "upload"):
            self.writes.append("upload")
            self.assertTrue(self.release["draft"])
            for filename in args[3:args.index("--repo")]:
                file = Path(filename)
                digest = hashlib.sha256(file.read_bytes()).hexdigest()
                asset = {"name": file.name, "size": file.stat().st_size, "digest": "sha256:" + digest, "state": "uploaded"}
                self.release["assets"] = [item for item in self.release["assets"] if item["name"] != file.name]
                self.release["assets"].append(asset)
            if self.corrupt_digest:
                self.release["assets"][0]["digest"] = None
            return ""
        if args == ("api", self.release_id):
            return json.dumps(self.release)
        if args[:4] == ("api", "--method", "PATCH", self.release_id):
            self.writes.append("publish")
            self.assertTrue(self.release["draft"])
            self.assertEqual(len(self.release["assets"]), 11)
            self.assertIn("draft=false", args)
            self.assertIn("prerelease=false", args)
            self.assertIn("make_latest=legacy", args)
            self.assertIn("body=@" + str(self.notes), args)
            self.release["draft"] = False
            return json.dumps(self.release)
        self.fail(args)

    def publish(self):
        publisher.publish("test-own/foliowake", "v1.2.3", self.directory, self.notes)

    def test_publish_once_and_never_modify_a_published_release(self):
        self.publish()
        self.assertEqual(self.writes, ["create", "upload", "publish"])
        self.publish()
        (self.directory / "foliowake-1.2.3-android.apk").write_bytes(b"mismatch")
        with self.assertRaisesRegex(SystemExit, "Опубликованный v1.2.3 отличается"):
            self.publish()
        self.assertEqual(self.writes, ["create", "upload", "publish"])

    def test_corrupt_remote_asset_keeps_the_draft_and_allows_repair(self):
        self.corrupt_digest = True
        with self.assertRaisesRegex(SystemExit, "не совпали"):
            self.publish()
        self.assertTrue(self.release["draft"])
        self.assertEqual(self.writes, ["create", "upload"])
        self.corrupt_digest = False
        self.publish()
        self.assertFalse(self.release["draft"])
        self.assertEqual(self.writes, ["create", "upload", "upload", "publish"])

    def test_incomplete_local_release_never_calls_github(self):
        (self.directory / "SHA256SUMS").unlink()
        with self.assertRaisesRegex(SystemExit, "Неполный комплект"):
            self.publish()
        self.assertEqual(self.writes, [])


if __name__ == "__main__":
    unittest.main()
