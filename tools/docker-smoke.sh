#!/usr/bin/env bash
# Smoke-test a built delos-dlna image: first-start admin, /media as a library, ffmpeg
# (scan + probe a real file), the built-in rtorrent, file ownership, and the client mode.
#   tools/docker-smoke.sh IMAGE
set -euo pipefail
IMG="${1:?usage: docker-smoke.sh IMAGE}"
W=$(mktemp -d); mkdir -p "$W/media/Smoke Test (2020)" "$W/data" "$W/client"
chmod -R 777 "$W"
cleanup() { docker logs dd-smoke 2>&1 | tail -40; docker rm -f dd-smoke dd-client >/dev/null 2>&1 || true; }
trap cleanup EXIT
docker run -d --name dd-smoke -p 18220:8220 -e PUID="$(id -u)" -e PGID="$(id -g)" \
  -v "$W/media:/media" -v "$W/data:/data" "$IMG" >/dev/null
B=http://127.0.0.1:18220
for _ in $(seq 1 60); do curl -fs "$B/api/info" >/dev/null && break; sleep 1; done
curl -fs "$B/api/info" | grep -q '"delos-dlna"' || { echo "::error::server not answering"; exit 1; }
PASS=$(docker logs dd-smoke 2>&1 | sed -n 's/.*password  : //p' | head -1)
[ -n "$PASS" ] || { echo "::error::no first-start password in the logs"; exit 1; }
TOK=$(curl -fs -XPOST "$B/api/login" -d "{\"name\":\"admin\",\"password\":\"$PASS\"}" | python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])')
H="Authorization: Bearer $TOK"
curl -fs "$B/api/me" -H "$H" | grep -q '"admin":true' || { echo "::error::login failed"; exit 1; }
# the image's ffmpeg makes a small DTS film in the library
docker exec -u "$(id -u):$(id -g)" dd-smoke ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=size=320x180:rate=24:duration=5 \
  -f lavfi -i sine=duration=5 -c:v libx264 -preset ultrafast -c:a dca -strict -2 -ac 2 "/media/Smoke Test (2020)/Smoke Test (2020).mkv"
curl -fs -XPOST "$B/api/admin/scan" -H "$H" >/dev/null
for _ in $(seq 1 30); do curl -fs "$B/api/library" -H "$H" | grep -q '"dca"\|"dts"' && break; sleep 1; done
curl -fs "$B/api/library" -H "$H" | grep -q '"dca"\|"dts"' || { echo "::error::scan / ffprobe didn't read the DTS track"; curl -s "$B/api/library" -H "$H"; exit 1; }
ID=$(curl -fs "$B/api/library" -H "$H" | python3 -c 'import sys,json;print(json.load(sys.stdin)["items"][0]["id"])')
curl -fs "$B/api/convert/$ID.mkv?a=0&ch=2" -H "$H" -o "$W/conv.mkv"
python3 - "$W/conv.mkv" <<'PY' || { echo "::error::conversion produced nothing"; exit 1; }
import sys, os
assert os.path.getsize(sys.argv[1]) > 10000, os.path.getsize(sys.argv[1])
PY
# the built-in rtorrent answers
for _ in $(seq 1 20); do curl -fs "$B/api/admin/torrents" -H "$H" | grep -q '"version":"0' && break; sleep 1; done
curl -fs "$B/api/admin/torrents" -H "$H" | grep -q '"version":"0' || { echo "::error::built-in rtorrent not reachable"; curl -s "$B/api/admin/torrents" -H "$H"; exit 1; }
# no self-update inside Docker
curl -fs "$B/api/admin/update" -H "$H" | grep -q 'docker compose pull' || { echo "::error::self-update should be off in Docker"; exit 1; }
# files are owned by PUID:PGID
OWN=$(stat -c '%u:%g' "$W/media/Smoke Test (2020)/Smoke Test (2020).mkv")
[ "$OWN" = "$(id -u):$(id -g)" ] || { echo "::error::files owned by $OWN"; exit 1; }
# client mode: the settings page with a password
docker run -d --name dd-client --network host -e PUID="$(id -u)" -e PGID="$(id -g)" -e DELOS_UI=0.0.0.0:18210 -v "$W/client:/data" "$IMG" client >/dev/null
for _ in $(seq 1 30); do curl -fs -o /dev/null "http://127.0.0.1:18210/api/status" && break; sleep 1; done
curl -fs "http://127.0.0.1:18210/api/status" | grep -q '"dlna"' || { echo "::error::client not answering"; docker logs dd-client; exit 1; }
docker logs dd-client 2>&1 | grep -q 'password:' || { echo "::error::client printed no page password"; exit 1; }
echo "smoke test passed"
