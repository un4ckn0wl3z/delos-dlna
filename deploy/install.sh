#!/usr/bin/env bash
# delos-dlna installer for Linux — no root, no package manager (seedboxes, NAS, a Raspberry Pi).
#
# The server, on the seedbox:
#   curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | MEDIA_ROOT=~/torrents bash
#
# The client, on a Linux box at home next to the TV (its page then opens from other devices with a password):
#   curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | ROLE=client bash
#
# Env (all optional):
#   ROLE             server (default) | client
#   MEDIA_ROOT       server: a folder to add as a library ("Media", films and series found by themselves)
#   PORT             server: listen port (default: random free port 20000-39999, kept on re-install)
#                    client: settings page port (default 8210)
#   DD_USER          server: admin name (default: $USER)
#   DD_PASS          server: admin password / client: settings page password (default: random, kept)
#   DD_DIR           install folder (default: ~/delos-dlna, or ~/delos-dlna-client)
#   DD_VERSION       release, e.g. v0.2.0 (default: the latest)
#   DD_BINARY        use this local binary instead of downloading
#   INSTALL_RTORRENT server: 1 = install rtorrent (static build) when none is found, 0 = don't (default: ask)
#
# Running it again upgrades and keeps the port, passwords and settings.
set -euo pipefail

REPO="un4ckn0wl3z/delos-dlna"
ROLE="${ROLE:-server}"
case "$ROLE" in server|client) ;; *) echo "ROLE must be server or client" >&2; exit 2 ;; esac
DEF_DIR="$HOME/delos-dlna"; [ "$ROLE" = client ] && DEF_DIR="$HOME/delos-dlna-client"
DIR="${DD_DIR:-$DEF_DIR}"
BIN="$DIR/bin"
ENVF="$DIR/delos-dlna.env"
say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31mERROR:\033[0m %s\n' "$*" >&2; exit 1; }

fetch() { # url dest
  if command -v curl >/dev/null 2>&1; then curl -fL --retry 3 --progress-bar -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then wget -q -O "$2" "$1"
  else die "need curl or wget"; fi
}

[ "$(uname -s)" = Linux ] || die "this installer is for Linux — on Windows and macOS, download the release and run delos-dlna"
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  armv7l|armv7|armhf) ARCH=armv7 ;;
  *) die "unsupported CPU: $(uname -m)" ;;
esac

mkdir -p "$BIN"
chmod 700 "$DIR"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT

# keep the previous settings
if [ -f "$ENVF" ]; then
  # shellcheck disable=SC1090
  . "$ENVF"
fi

# ---------------------------------------------------------------- delos-dlna
if [ -n "${DD_BINARY:-}" ]; then
  say "Using the local binary $DD_BINARY"
  cp "$DD_BINARY" "$BIN/delos-dlna.new"
else
  TAG="${DD_VERSION:-}"
  if [ -z "$TAG" ]; then
    # the latest release's tag, from the redirect of /releases/latest
    TAG="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null | sed 's#.*/tag/##')" || true
    [ -n "$TAG" ] && [ "${TAG#v}" != "$TAG" ] || die "can't find the latest release (set DD_VERSION=v0.2.0)"
  fi
  V="${TAG#v}"
  NAME="delos-dlna-$V-linux-$ARCH"
  say "Downloading delos-dlna $TAG ($ARCH)"
  fetch "https://github.com/$REPO/releases/download/$TAG/$NAME.tar.gz" "$TMP/dd.tar.gz"
  fetch "https://github.com/$REPO/releases/download/$TAG/SHA256SUMS" "$TMP/SHA256SUMS"
  want="$(grep " $NAME.tar.gz\$" "$TMP/SHA256SUMS" | cut -d' ' -f1)"
  got="$(sha256sum "$TMP/dd.tar.gz" | cut -d' ' -f1)"
  [ -n "$want" ] && [ "$want" = "$got" ] || die "checksum mismatch for $NAME.tar.gz"
  tar -xzf "$TMP/dd.tar.gz" -C "$TMP"
  cp "$TMP/$NAME/delos-dlna" "$BIN/delos-dlna.new"
fi
chmod +x "$BIN/delos-dlna.new"
mv -f "$BIN/delos-dlna.new" "$BIN/delos-dlna"
"$BIN/delos-dlna" version

# ---------------------------------------------------------------- ffmpeg / ffprobe
FFMPEG=""
if [ -x "$BIN/ffmpeg" ] && [ -x "$BIN/ffprobe" ]; then
  FFMPEG="$BIN/ffmpeg"
elif command -v ffmpeg >/dev/null 2>&1 && command -v ffprobe >/dev/null 2>&1; then
  say "Using the system's ffmpeg: $(command -v ffmpeg)"
else
  say "Downloading a static ffmpeg"
  ok=0
  case $ARCH in amd64) JV=amd64 BT=linux64 ;; arm64) JV=arm64 BT=linuxarm64 ;; armv7) JV=armhf BT="" ;; esac
  for u in "https://johnvansickle.com/ffmpeg/releases/ffmpeg-release-$JV-static.tar.xz" \
           ${BT:+"https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-$BT-gpl.tar.xz"}; do
    if fetch "$u" "$TMP/ff.tar.xz" && mkdir -p "$TMP/ff" && tar -xJf "$TMP/ff.tar.xz" -C "$TMP/ff"; then ok=1; break; fi
    echo "  (failed: $u)"
  done
  if [ $ok = 1 ]; then
    f=$(find "$TMP/ff" -type f -name ffmpeg -perm -u+x | head -1)
    p=$(find "$TMP/ff" -type f -name ffprobe -perm -u+x | head -1)
    if [ -n "$f" ] && [ -n "$p" ]; then cp "$f" "$p" "$BIN/"; FFMPEG="$BIN/ffmpeg"; fi
  fi
  [ -n "$FFMPEG" ] || echo "  (no ffmpeg — get it later with \"Download ffmpeg\" on the web page)"
fi

port_busy() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
rand() { LC_ALL=C tr -dc "$1" </dev/urandom 2>/dev/null | head -c "$2" || true; }

# ---------------------------------------------------------------- rtorrent (server: torrents into the libraries)
RT_DIR="$DIR/rtorrent"
RT_SOCK=""
if [ "$ROLE" = server ]; then
  # an rtorrent that already runs (or is set up) for this user — a bare binary on PATH doesn't count
  have_rtorrent() {
    pgrep -u "$(id -u)" -x rtorrent >/dev/null 2>&1 \
      || [ -f "$HOME/.rtorrent.rc" ] || [ -f "$HOME/.config/rtorrent/rtorrent.rc" ]
  }
  if [ -f "$RT_DIR/rtorrent.rc" ]; then
    say "Updating the rtorrent installed by delos-dlna"
    WANT_RT=1
  elif have_rtorrent; then
    say "Found rtorrent on this machine — delos-dlna will use it for torrents"
    WANT_RT=0
  else
    WANT_RT="${INSTALL_RTORRENT:-}"
    if [ -z "$WANT_RT" ]; then
      if [ -r /dev/tty ] && [ -w /dev/tty ]; then
        printf '\033[1;36m==>\033[0m rtorrent was not found. Install it (no root needed) to download torrents into your libraries? [Y/n] ' >/dev/tty
        read -r ans </dev/tty || ans=n
        case "$ans" in n|N|no|NO) WANT_RT=0 ;; *) WANT_RT=1 ;; esac
      else
        WANT_RT=0
        echo "  (rtorrent not found; run again with INSTALL_RTORRENT=1 to install it)"
      fi
    fi
  fi
  if [ "$WANT_RT" = 1 ]; then
    [ "$ARCH" = armv7 ] && die "there's no static rtorrent for armv7 — install rtorrent yourself, or run again with INSTALL_RTORRENT=0"
    # fully static rTorrent builds (github.com/jesec/rtorrent)
    say "Downloading rtorrent ($ARCH)"
    fetch "https://github.com/jesec/rtorrent/releases/latest/download/rtorrent-linux-$ARCH" "$BIN/rtorrent.new" \
      || die "could not download rtorrent; run again with INSTALL_RTORRENT=0 to skip it"
    chmod +x "$BIN/rtorrent.new"
    mv -f "$BIN/rtorrent.new" "$BIN/rtorrent"
    mkdir -p "$RT_DIR/session" "$RT_DIR/downloads"
    RT_PORT="$(cat "$RT_DIR/port" 2>/dev/null || true)"
    if [ -z "$RT_PORT" ]; then
      for _ in $(seq 1 50); do c=$(( 40000 + RANDOM % 20000 )); port_busy "$c" || { RT_PORT=$c; break; }; done
      echo "$RT_PORT" >"$RT_DIR/port"
    fi
    if [ ! -f "$RT_DIR/rtorrent.rc" ]; then
      cat > "$RT_DIR/rtorrent.rc" <<EOF
# written by the delos-dlna installer — edit freely, it is kept when you install again
directory.default.set = $RT_DIR/downloads
session.path.set = $RT_DIR/session
network.scgi.open_local = $RT_DIR/rtorrent.sock
system.daemon.set = true
network.port_range.set = $RT_PORT-$RT_PORT
network.port_random.set = no
dht.mode.set = auto
dht.port.set = $RT_PORT
protocol.pex.set = yes
trackers.use_udp.set = yes
throttle.max_uploads.set = 100
throttle.max_uploads.global.set = 250
throttle.min_peers.normal.set = 20
throttle.max_peers.normal.set = 80
pieces.hash.on_completion.set = no
encoding.add = utf8
schedule2 = session_save, 1200, 1200, ((session.save))
EOF
    fi
    RT_SOCK="$RT_DIR/rtorrent.sock"
  fi
fi

# ---------------------------------------------------------------- settings
if [ "$ROLE" = server ]; then
  if [ -z "${PORT:-}" ]; then PORT="${DELOS_ADDR:-}"; PORT="${PORT##*:}"; fi
  if [ -z "${PORT:-}" ]; then
    for _ in $(seq 1 50); do c=$(( 20000 + RANDOM % 20000 )); port_busy "$c" || { PORT=$c; break; }; done
  fi
else
  if [ -z "${PORT:-}" ]; then PORT="${DELOS_UI:-}"; PORT="${PORT##*:}"; fi
  PORT="${PORT:-8210}"
fi
[ -n "${PORT:-}" ] || die "no free port found; set PORT=..."
DD_PASS="${DD_PASS:-${DELOS_UI_PASSWORD:-}}"
[ "$ROLE" = client ] && [ -z "$DD_PASS" ] && DD_PASS="$(rand 'A-Za-z0-9' 16)"

umask 077
{
  echo "ROLE='$ROLE'"
  echo "DELOS_DLNA_DATA='$DIR/data'"
  [ -n "$FFMPEG" ] && echo "DELOS_FFMPEG='$FFMPEG'"
  if [ "$ROLE" = server ]; then
    echo "DELOS_ADDR=':$PORT'"
    [ -n "$RT_SOCK" ] && echo "DELOS_RTORRENT='$RT_SOCK'"
  else
    echo "DELOS_UI='0.0.0.0:$PORT'"
    echo "DELOS_UI_PASSWORD='$DD_PASS'"
  fi
} > "$ENVF"
umask 022

# ---------------------------------------------------------------- run script
cat > "$DIR/run.sh" <<'EOF'
#!/usr/bin/env bash
# usage: run.sh {start|stop|restart|status|ensure|version|log|useradd NAME PASSWORD [-admin]|libadd NAME FOLDER [-type auto]}
DIR="$(cd "$(dirname "$0")" && pwd)"
PID="$DIR/delos-dlna.pid"
RT="$DIR/rtorrent"
set -a; . "$DIR/delos-dlna.env"; set +a
running() { [ -f "$PID" ] && kill -0 "$(cat "$PID")" 2>/dev/null; }
rt_running() { [ -f "$RT/rtorrent.pid" ] && kill -0 "$(cat "$RT/rtorrent.pid")" 2>/dev/null; }
rt_start() {
  [ -f "$RT/rtorrent.rc" ] && [ -x "$DIR/bin/rtorrent" ] || return 0
  rt_running && return 0
  rm -f "$RT/rtorrent.sock" "$RT/session/rtorrent.lock"
  nohup "$DIR/bin/rtorrent" -n -o import="$RT/rtorrent.rc" >>"$RT/rtorrent.log" 2>&1 &
  echo $! >"$RT/rtorrent.pid"
  sleep 1
  rt_running && echo "rtorrent started (pid $(cat "$RT/rtorrent.pid"))" || { echo "rtorrent failed to start, see $RT/rtorrent.log"; tail -5 "$RT/rtorrent.log"; }
}
rt_stop() { rt_running && kill "$(cat "$RT/rtorrent.pid")" && echo "rtorrent stopped"; rm -f "$RT/rtorrent.pid"; }
start() {
  running && { echo "already running (pid $(cat "$PID"))"; return; }
  nohup "$DIR/bin/delos-dlna" "$ROLE" >>"$DIR/delos-dlna.log" 2>&1 &
  echo $! >"$PID"
  sleep 1
  running && echo "delos-dlna $ROLE started (pid $(cat "$PID"))" || { echo "failed to start, see $DIR/delos-dlna.log"; tail -5 "$DIR/delos-dlna.log"; exit 1; }
}
stop() { running && kill "$(cat "$PID")" && echo stopped; rm -f "$PID"; }
case "${1:-start}" in
  start) rt_start; start ;;
  stop) stop; rt_stop ;;
  restart) stop; sleep 1; rt_start; start ;;
  status) running && echo "running (pid $(cat "$PID"))" || echo "not running"
          [ -f "$RT/rtorrent.rc" ] && { rt_running && echo "rtorrent running (pid $(cat "$RT/rtorrent.pid"))" || echo "rtorrent not running"; } ;;
  ensure) rt_running || rt_start; running || start ;;
  version) "$DIR/bin/delos-dlna" version ;;
  log) tail -n 50 -f "$DIR/delos-dlna.log" ;;
  useradd|libadd) [ "$ROLE" = server ] || { echo "only for the server"; exit 2; }; exec "$DIR/bin/delos-dlna" server "$@" ;;
  *) echo "usage: $0 {start|stop|restart|status|version|log|useradd NAME PASSWORD [-admin]|libadd NAME FOLDER [-type auto|movies|tv|music]}"; exit 2 ;;
esac
EOF
chmod +x "$DIR/run.sh"

# ---------------------------------------------------------------- first install: admin + library
NEW_ADMIN=""
if [ "$ROLE" = server ]; then
  if [ ! -f "$DIR/data/users.json" ]; then
    U="${DD_USER:-${USER:-admin}}"
    P="${DD_PASS:-$(rand 'A-Za-z0-9' 20)}"
    DELOS_DLNA_DATA="$DIR/data" "$BIN/delos-dlna" server useradd "$U" "$P" -admin >/dev/null
    NEW_ADMIN="$U:$P"
  fi
  if [ -n "${MEDIA_ROOT:-}" ]; then
    MEDIA_ROOT="${MEDIA_ROOT/#\~/$HOME}"
    [ -d "$MEDIA_ROOT" ] || die "MEDIA_ROOT '$MEDIA_ROOT' does not exist"
    DELOS_DLNA_DATA="$DIR/data" "$BIN/delos-dlna" server libadd Media "$MEDIA_ROOT" >/dev/null 2>&1 && say "Library \"Media\": $MEDIA_ROOT" || true
  fi
fi

# ---------------------------------------------------------------- start + start on boot
"$DIR/run.sh" restart

if command -v crontab >/dev/null 2>&1; then
  ( { crontab -l 2>/dev/null | grep -v "$DIR/run.sh" || true; } ;
    echo "@reboot $DIR/run.sh start >/dev/null 2>&1" ;
    echo "*/5 * * * * $DIR/run.sh ensure >/dev/null 2>&1" ) | crontab - \
    && say "crontab: starts on reboot + checks every 5 minutes"
else
  echo "  (no crontab — after a reboot, start it with: $DIR/run.sh start)"
fi

HOST="$(hostname -f 2>/dev/null || hostname)"
G=$(printf '\033[1;32m'); N=$(printf '\033[0m')
echo
if [ "$ROLE" = server ]; then
  echo "${G}delos-dlna server is running${N}"
  echo "  Web page  : http://$HOST:$PORT/"
  if [ -n "$NEW_ADMIN" ]; then
    echo "  Admin     : ${NEW_ADMIN%%:*}"
    echo "  Password  : ${NEW_ADMIN#*:}"
  else
    echo "  Users     : unchanged (manage them on the web page)"
  fi
  [ -n "$RT_SOCK" ] && printf '  rtorrent  : installed · port %s (open it in the firewall for incoming peers)\n' "$(cat "$RT_DIR/port")"
  cat <<EOF
  Manage    : $DIR/run.sh {start|stop|restart|status|log|version}
  Users     : $DIR/run.sh useradd NAME PASSWORD [-admin]
  Libraries : on the web page, or $DIR/run.sh libadd NAME FOLDER
  Log       : $DIR/delos-dlna.log

At home, run the client next to the TV and sign in with http://$HOST:$PORT
(a Delos server works too). It updates itself from GitHub releases (Settings).
EOF
else
  IP="$(hostname -I 2>/dev/null | awk '{print $1}')"
  echo "${G}delos-dlna client is running${N} — your TVs can see it now"
  echo "  Settings  : http://${IP:-$HOST}:$PORT/   (from any device at home)"
  echo "  Password  : $DD_PASS   (any user name)"
  cat <<EOF
  Manage    : $DIR/run.sh {start|stop|restart|status|log|version}
  Log       : $DIR/delos-dlna.log

Open the settings page and sign in to your delos-dlna or Delos server.
EOF
fi
