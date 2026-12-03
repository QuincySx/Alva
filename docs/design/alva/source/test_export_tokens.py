# INPUT: The Kit exporter, sample SmallPen replies and a temporary Kit directory.
# OUTPUT: Regression tests for publishing one complete Go Kit design snapshot.
# POS: Runs without an installed SmallPen CLI from the Kit theme test suite.
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import export_tokens as exporter


class ExportTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve() / "kit"
        self.names = Path(temporary.name) / "names.json"
        self.names.write_text('{"tokens":[],"derived":[]}', encoding="utf-8")
        self.root.mkdir()
        self.output = self.root / "design.json"
        self.output.write_bytes(b"previous snapshot")
        self.token_reply = {"items": [], "page": {"hasMore": False}, "revision": "r1"}
        self.component_reply = {"text": "Button · 1 variant", "revision": "r1"}

    def sync(self):
        replies = [json.dumps(self.token_reply), json.dumps(self.component_reply)]
        with patch.object(exporter, "NAMES", self.names), patch.object(exporter, "smallpen", side_effect=replies):
            exporter.sync(self.root)

    def assert_unchanged(self):
        self.assertEqual(self.output.read_bytes(), b"previous snapshot")
        self.assertEqual(list(self.root.iterdir()), [self.output])

    def test_invalid_catalog(self):
        self.component_reply["text"] = "unreadable"
        with self.assertRaisesRegex(exporter.Mismatch, "component"):
            self.sync()
        self.assert_unchanged()

    def test_mixed_revisions(self):
        self.component_reply["revision"] = "r2"
        with self.assertRaisesRegex(exporter.Mismatch, "revision"):
            self.sync()
        self.assert_unchanged()

    def test_failed_replace(self):
        with patch.object(os, "replace", side_effect=PermissionError("busy")):
            with self.assertRaises(PermissionError):
                self.sync()
        self.assert_unchanged()

    def test_complete_snapshot_and_repeat(self):
        self.sync()
        self.assertEqual(json.loads(self.output.read_bytes()), {
            "version": 1, "tokens": [], "components": [{"name": "Button", "variants": 1, "axes": []}]
        })
        os.utime(self.output, (1000000000, 1000000000))
        self.sync()
        self.assertEqual(self.output.stat().st_mtime, 1000000000)
        self.assertEqual(list(self.root.iterdir()), [self.output])


if __name__ == "__main__":
    unittest.main()
