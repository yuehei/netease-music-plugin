import io
import sqlite3
import tempfile
import unittest
import urllib.error
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest.mock import patch

from export_artist_avatars import artist_image_url, download_image, load_artist_mappings, main
from export_lyrics import resolve_track, write_lrc


class ExportPrivacyTest(unittest.TestCase):
    def test_placeholder_falls_back_to_cover(self):
        default = "https://p3.music.126.net/art/18686200114669622.jpg?param=123"
        cover = "https://p4.music.126.net/cover.jpg"
        self.assertEqual(artist_image_url({"avatar": default, "cover": cover}), cover)
        self.assertIsNone(artist_image_url({"avatar": default, "cover": default}))
        self.assertEqual(artist_image_url({"avatar": cover, "cover": default}), cover)

    def test_default_cover_is_not_exported(self):
        avatar = "https://p3.music.126.net/art/18686200114669622.jpg"
        default = "https://p2.music.126.net/art/5639395138885805.jpg?param=300y300"
        other = "https://images.example/5639395138885805.jpg"
        self.assertIsNone(artist_image_url({"avatar": avatar, "cover": default}))
        self.assertIsNone(artist_image_url({"cover": default}))
        self.assertEqual(artist_image_url({"avatar": default, "cover": other}), other)

    def test_manual_and_alias_mappings_are_protected(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "kvstore.db"
            db = sqlite3.connect(path)
            db.execute("CREATE TABLE kvstore (key TEXT, value TEXT, expires_at DATETIME)")
            db.execute("INSERT INTO kvstore VALUES (?,?,?)",
                       ("artist:expired", '{"artistId":5,"method":"fallback"}', "2000-01-01"))
            db.executemany("INSERT INTO kvstore (key, value) VALUES (?,?)", [
                ("artist:a", '{"artistId":1,"method":"alias"}'),
                ("artist:b", '{"artistId":2,"manual":true}'),
                ("artist:c", '{"artistId":3,"method":"normalized"}'),
                ("artist:d", '{"artistId":4}'),
            ])
            db.commit()
            db.close()
            self.assertCountEqual(load_artist_mappings(path), [
                ("a", 1, True), ("b", 2, True), ("c", 3, True), ("d", 4, False)
            ])

    def test_export_uses_cover_when_avatar_is_a_placeholder(self):
        with tempfile.TemporaryDirectory() as tmp:
            db = Path(tmp) / "cache.db"
            db.touch()
            artist = {"name": "Example", "avatar": "https://p3.music.126.net/art/18686200114669622.jpg",
                      "cover": "https://p4.music.126.net/cover.jpg"}
            with (
                patch("sys.argv", ["export", "--db", str(db), "--api", "https://api.example.com", "--output", tmp]),
                patch("export_artist_avatars.load_artist_mappings", return_value=[("example", 7, False)]),
                patch("export_artist_avatars.fetch_artist_detail", return_value=artist),
                patch("export_artist_avatars.download_image", return_value=(b"cover", ".jpg")) as download,
                redirect_stdout(io.StringIO()),
            ):
                main()
            download.assert_called_once_with(artist["cover"])
            self.assertEqual((Path(tmp) / "Example.jpg").read_bytes(), b"cover")

    def test_private_url_is_not_logged(self):
        buf = io.StringIO()
        url = "https://example.com/art?token=private-value"
        with patch("urllib.request.urlopen", side_effect=urllib.error.URLError(url)), redirect_stderr(buf):
            self.assertIsNone(download_image(url))
        self.assertNotIn("private-value", buf.getvalue())
        self.assertNotIn("example.com", buf.getvalue())

    def test_rejects_local_files_and_url_credentials(self):
        with patch("urllib.request.urlopen") as request:
            self.assertIsNone(download_image("file:///example.png"))
            self.assertIsNone(download_image("https://user:pass@example.com/art"))
            request.assert_not_called()

    def test_symlinks_cannot_redirect_lyrics_outside_library(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            library = root / "library"
            library.mkdir()
            target = root / "outside"
            target.write_text("untouched")
            (library / "track.mp3").symlink_to(target)
            self.assertIsNone(resolve_track(library, "track.mp3"))
            (library / "other.lrc").symlink_to(target)
            with redirect_stderr(io.StringIO()):
                self.assertEqual(write_lrc(library / "other.mp3", "new", True, False), "failed")
            self.assertEqual(target.read_text(), "untouched")
