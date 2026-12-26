import json
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from contextlib import closing
from pathlib import Path


class CacheToolTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.db = Path(tmp.name) / "plugin #1.db"
        with closing(sqlite3.connect(self.db)) as conn, conn:
            conn.execute("CREATE TABLE kvstore(key TEXT PRIMARY KEY, value BLOB, size INTEGER, expires_at DATETIME)")
            conn.executemany("INSERT INTO kvstore VALUES(?,?,?,?)", [
                ("song:artist:title", json.dumps({"songId": 123}), 15, None),
                ("lyrics:123", json.dumps({"text": "hidden lyrics"}), 24, None),
                ("song:old", "{}", 2, "2000-01-01 00:00:00"),
            ])

    def run_tool(self, *args):
        return subprocess.check_output(
            [sys.executable, str(Path(__file__).with_name("cache_tool.py")), str(self.db), *args],
            text=True, timeout=10)

    def test_diagnostic(self):
        self.assertIn("song\t2\t1", self.run_tool("stats"))
        result = self.run_tool("find", "123")
        self.assertIn("song:artist:title", result)
        self.assertIn("lyrics:123", result)
        self.assertNotIn("hidden lyrics", result)
        self.assertNotIn("song:artist:title", self.run_tool("find", "12"))

    def test_preview_and_backup(self):
        self.run_tool("delete", "--expired")
        self.assertIn("song:old", self.run_tool("find", "old"))
        self.run_tool("delete", "--expired", "--apply")
        self.assertNotIn("song:old", self.run_tool("find", "old"))
        with closing(sqlite3.connect(next(self.db.parent.glob("*.bak")))) as backup:
            self.assertEqual(backup.execute("SELECT count(*) FROM kvstore").fetchone()[0], 3)
            self.assertEqual(backup.execute("PRAGMA integrity_check").fetchone()[0], "ok")
        self.run_tool("delete", "--key", "song:artist:title", "--apply")
        self.assertNotIn("song:artist:title", self.run_tool("find", "123"))
        self.assertIn("lyrics:123", self.run_tool("find", "123"))


if __name__ == "__main__":
    unittest.main()
