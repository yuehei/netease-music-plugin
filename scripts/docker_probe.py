"""Run inside the isolated network namespace created by docker_test.sh."""
import json
import secrets
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlencode, urlsplit
from urllib.request import Request, urlopen

calls = []


class Fixture(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlsplit(self.path)
        args = parse_qs(url.query)
        calls.append((url.path, self.headers.get("Cookie"), args.get("cookie")))
        if url.path == "/artist/top/song":
            self.send_response(429)
            self.send_header("Retry-After", "60")
            self.end_headers()
            return
        if url.path == "/search" and args["type"] == ["1"]:
            song = {"name": "Probe", "artists": [{"name": "Fixture"}]}
            result = {"result": {"songs": [
                dict(song, id=1, duration=90000, album={"name": "Live"}),
                dict(song, id=2, duration=15000, album={"name": "Studio"}),
            ]}}
        elif url.path == "/lyric/new" and args["id"] == ["2"]:
            result = {k: {"lyric": "[00:01.00]" + v} for k, v in
                      (("lrc", "あ"), ("romalrc", "a"), ("tlyric", "啊"))}
        elif url.path == "/search" and args["type"] == ["100"]:
            result = {"result": {"artists": [{"name": "Fixture", "id": 30}]}}
        elif url.path == "/artist/album":
            later = args.get("offset") == ["1"]
            album = {"id": 33, "name": "Studio"} if later else {"id": 32, "name": "Studio (Live)"}
            result = {"hotAlbums": [album], "more": not later}
        elif url.path == "/album" and args["id"] == ["33"]:
            result = {"album": {"id": 33, "description": "Paged fixture"}}
        else:
            result = {"result": {"artists": []}}
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(dict(result, code=200)).encode())


def wait_for(fn):
    for _ in range(60):
        try:
            if value := fn():
                return value
        except OSError:
            pass
        time.sleep(1)
    raise TimeoutError(f"Navidrome not ready: {calls}")


if sys.argv[1:] != ["--isolated-fixture"]:
    sys.exit("Run make test-docker from the repository root.")

base = "http://127.0.0.1:4533"
credentials = {"username": "fixture", "password": secrets.token_hex(16)}
server = HTTPServer(("127.0.0.1", 9090), Fixture)
threading.Thread(target=server.serve_forever, daemon=True).start()
wait_for(lambda: urlopen(base + "/ping", timeout=2).read())
with urlopen(Request(base + "/auth/createAdmin", json.dumps(credentials).encode(),
                     {"Content-Type": "application/json"}), timeout=10):
    pass


def rest(method, **params):
    query = urlencode(dict(u=credentials["username"], p=credentials["password"],
                           v="1.16.1", c="fixture", f="json", **params))
    with urlopen(base + "/rest/" + method + "?" + query, timeout=15) as resp:
        data = json.load(resp)["subsonic-response"]
    assert data["status"] == "ok", data
    return data


songs = wait_for(lambda: rest("search3", query="Probe")["searchResult3"].get("song"))
for _ in range(2):
    response = rest("getLyricsBySongId", id=songs[0]["id"])
    assert "あ（a）（啊）" in json.dumps(response, ensure_ascii=False), response
assert sum(path == "/lyric/new" for path, _, _ in calls) == 1, calls
album = rest("getAlbumInfo2", id=songs[0]["albumId"])
assert "Paged fixture" in json.dumps(album), album
for _ in range(2):
    rest("getTopSongs", artist="Fixture", count=5)
assert sum(path == "/artist/top/song" for path, _, _ in calls) == 1, calls
assert all(not cookie and not param for _, cookie, param in calls), calls
print("PASS: version matching, merged lyrics, cache reuse, album pagination, throttle backoff and anonymous public requests")
