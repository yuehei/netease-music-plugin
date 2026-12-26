#!/usr/bin/env bash
# Disposable Navidrome, silent test track and loopback-only mock. No published ports.
set -euo pipefail
cd "$(dirname "$0")/.."
nd=$(docker create --network none --entrypoint sh \
    -e ND_PLUGINS_ENABLED=true -e ND_LYRICSPRIORITY=netease-music \
    -e ND_AGENTS=netease-music -e ND_ENABLEINSIGHTSCOLLECTOR=false \
    -e ND_LOGLEVEL=debug deluan/navidrome:0.66.0 -ec '
    mkdir -p /data/plugins
    cp /tmp/netease-music.ndp /data/plugins/
    ffmpeg -loglevel error -y -f lavfi -i anullsrc -t 15 -metadata title=Probe \
        -metadata artist=Fixture -metadata album=Studio /music/probe.flac
    exec navidrome')
cleanup() {
    if [[ $? -ne 0 ]]; then docker logs --tail 50 "$nd" >&2; fi
    docker rm -fv "$nd" >/dev/null
}
trap cleanup EXIT
docker cp netease-music.ndp "$nd:/tmp/"
docker start "$nd" >/dev/null
wait_log() {
    for attempt in {1..75}; do
        if docker logs "$nd" 2>&1 | grep -F "$1" >/dev/null; then return; fi
        sleep 1
    done
    echo "Timeout waiting for $1" >&2
    return 1
}
wait_log "Discovered new plugin"
plugin() { docker exec "$nd" navidrome -n -l error plugin "$@"; }
plugin validate /data/plugins/netease-music.ndp
plugin edit netease-music --libraries 1 --no-write-access --restrict-hosts --allowed-hosts 127.0.0.1 \
    --config '{"api_endpoints":"http://127.0.0.1:9090","enable_lyrics":true,"lyrics_display_mode":"trilingual","music_u":"test-only"}'
plugin enable netease-music
docker restart "$nd" >/dev/null
wait_log "Loaded plugin"
docker run --rm -i --network "container:$nd" python:3.13-alpine python - --isolated-fixture < scripts/docker_probe.py
