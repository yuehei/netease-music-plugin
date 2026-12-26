import io
import tempfile
import unittest
import urllib.error
from contextlib import redirect_stderr
from pathlib import Path
from unittest.mock import patch

from export_artist_avatars import download_image
from export_lyrics import resolve_track, write_lrc


class ExportPrivacyTest(unittest.TestCase):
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
