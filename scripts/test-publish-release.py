#!/usr/bin/env python3
import hashlib
import importlib.util
import json
import subprocess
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
        for name in ("foliowake-1.2.3-android.apk", "foliowake-1.2.3-android.apk.json", "foliowake-1.2.3-2002003-dsm7-v1000.spk", "SHA256SUMS"):
            (self.directory / name).write_bytes(name.encode())
        self.release = None
        self.writes = []
        self.corrupt_digest = ""
        self.hidden_reads_after_create = 0
        self.hidden_release_reads = 0
        self.lose_create_reply = False
        self.created_tag = "v1.2.3"
        self.remote_ref = "refs/tags/v1.2.3"
        self.next_asset_id = 201
        self.release_id = "repos/test-own/foliowake/releases/123"
        gh = patch.object(publisher, "github", self.github)
        gh.start()
        self.addCleanup(gh.stop)

    def github(self, *args):
        if args[:3] == ("api", "--paginate", "--slurp"):
            if self.hidden_release_reads:
                self.hidden_release_reads -= 1
                return "[[]]"
            return json.dumps([[self.release]] if self.release else [[]])
        if args == ("api", "repos/test-own/foliowake/git/ref/tags/v1.2.3"):
            return json.dumps({"ref": self.remote_ref})
        if args[:4] == ("api", "--method", "POST", "repos/test-own/foliowake/releases"):
            self.writes.append("create")
            self.assertIsNone(self.release)
            self.assertIn("draft=true", args)
            self.assertIn("tag_name=v1.2.3", args)
            self.release = {"tag_name": self.created_tag, "id": 123, "draft": True, "prerelease": False, "assets": []}
            self.hidden_release_reads = self.hidden_reads_after_create
            if self.lose_create_reply:
                raise subprocess.CalledProcessError(1, args)
            return json.dumps(self.release)
        if args[:3] == ("api", "--method", "POST"):
            self.writes.append("upload")
            self.assertTrue(self.release["draft"])
            file = Path(args[args.index("--input") + 1])
            self.assertEqual(args[3], "https://uploads.github.com/" + self.release_id + "/assets?name=" + file.name)
            self.assertIn("Content-Type: application/octet-stream", args)
            self.assertNotIn(file.name, {asset["name"] for asset in self.release["assets"]})
            digest = hashlib.sha256(file.read_bytes()).hexdigest()
            asset = {
                "name": file.name, "id": self.next_asset_id, "size": file.stat().st_size,
                "digest": None if self.corrupt_digest and file.name.endswith(self.corrupt_digest) else "sha256:" + digest,
                "state": "uploaded",
            }
            self.next_asset_id += 1
            self.release["assets"].append(asset)
            return json.dumps(asset)
        if args[:3] == ("api", "--method", "DELETE"):
            self.writes.append("replace")
            self.assertTrue(self.release["draft"])
            identifier = int(args[3].removeprefix("repos/test-own/foliowake/releases/assets/"))
            assets = self.release["assets"]
            self.release["assets"] = [asset for asset in assets if asset["id"] != identifier]
            self.assertEqual(len(self.release["assets"]), len(assets) - 1)
            return ""
        if args == ("api", self.release_id):
            return json.dumps(self.release)
        if args[:4] == ("api", "--method", "PATCH", self.release_id):
            self.writes.append("publish")
            self.assertTrue(self.release["draft"])
            self.assertEqual(len(self.release["assets"]), 12)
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
        writes = ["create"] + ["upload"] * 12 + ["publish"]
        self.assertEqual(self.writes, writes)
        self.publish()
        (self.directory / "foliowake-1.2.3-android.apk").write_bytes(b"mismatch")
        with self.assertRaisesRegex(SystemExit, "Опубликованный v1.2.3 отличается"):
            self.publish()
        self.assertEqual(self.writes, writes)

    def test_upload_uses_created_id_when_listing_is_stale(self):
        self.hidden_reads_after_create = 4
        self.publish()
        self.assertEqual(self.hidden_release_reads, 4)
        self.assertFalse(self.release["draft"])

    def test_recovers_draft_after_lost_create_response(self):
        self.hidden_reads_after_create = 2
        self.lose_create_reply = True
        with patch.object(publisher.time, "sleep") as sleep:
            self.publish()
        self.assertEqual(sleep.call_count, 3)
        self.assertEqual(self.writes.count("create"), 1)
        self.assertFalse(self.release["draft"])

    def test_wrong_tag_in_create_response_does_not_upload(self):
        self.created_tag = "v1.2.4"
        with self.assertRaisesRegex(SystemExit, "Стабильный черновик"):
            self.publish()
        self.assertEqual(self.writes, ["create"])

    def test_missing_remote_ref_does_not_create(self):
        self.remote_ref = None
        with self.assertRaisesRegex(SystemExit, "Удалённый тег"):
            self.publish()
        self.assertEqual(self.writes, [])

    def test_corrupt_remote_asset_keeps_the_draft_and_allows_repair(self):
        self.corrupt_digest = ".apk"
        with self.assertRaisesRegex(SystemExit, "не совпали"):
            self.publish()
        self.assertTrue(self.release["draft"])
        writes = ["create"] + ["upload"] * 12
        self.assertEqual(self.writes, writes)
        self.corrupt_digest = ""
        self.publish()
        self.assertFalse(self.release["draft"])
        self.assertEqual(self.writes, writes + ["replace", "upload", "publish"])

    def test_corrupt_synology_asset_remains_in_the_draft(self):
        self.corrupt_digest = ".spk"
        with self.assertRaisesRegex(SystemExit, "не совпали"):
            self.publish()
        self.assertTrue(self.release["draft"])
        self.assertNotIn("publish", self.writes)

    def test_incomplete_local_release_never_calls_github(self):
        for name in ("SHA256SUMS", "foliowake-1.2.3-2002003-dsm7-v1000.spk"):
            with self.subTest(asset=name):
                asset = self.directory / name
                content = asset.read_bytes()
                asset.unlink()
                with self.assertRaisesRegex(SystemExit, "Неполный комплект"):
                    self.publish()
                self.assertEqual(self.writes, [])
                asset.write_bytes(content)


if __name__ == "__main__":
    unittest.main()
