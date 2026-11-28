#!/bin/sh
# Runs delos-dlna (and, for the server unless RTORRENT=0, a built-in rtorrent) as PUID:PGID,
# so files written to /media belong to your user on the host.
#   server (default): the media server on :8220
#   client:           the DLNA server for your TVs (needs network_mode: host; page on :8210)
set -e

PUID="${PUID:-1000}"; PGID="${PGID:-1000}"
if ! getent group "$PGID" >/dev/null 2>&1; then addgroup -g "$PGID" delos; fi
GROUP="$(getent group "$PGID" | cut -d: -f1)"
if ! getent passwd "$PUID" >/dev/null 2>&1; then adduser -D -H -u "$PUID" -G "$GROUP" -h /data/home delos; fi
export HOME=/data/home
mkdir -p /data/home
chown "$PUID:$PGID" /data /data/home 2>/dev/null || true
run() { su-exec "$PUID:$PGID" /usr/local/bin/delos-dlna "$@"; }

ROLE="${1:-server}"
case "$ROLE" in
server)
  # first start: an admin (random password, printed below) and /media as a library
  if [ ! -s /data/users.json ]; then
    U="${DD_USER:-admin}"
    P="${DD_PASS:-$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 16)}"
    run server useradd "$U" "$P" -admin >/dev/null
    echo "=================================================================="
    echo " delos-dlna first start — admin user: $U"
    [ -z "${DD_PASS:-}" ] && echo "                           password  : $P"
    echo " (change it on the web page → Settings → My password)"
    echo "=================================================================="
  fi
  if [ ! -s /data/settings.json ] && [ -d /media ] && [ "${MEDIA_LIBRARY:-1}" != "0" ]; then
    run server libadd "${MEDIA_LIBRARY_NAME:-Media}" /media >/dev/null 2>&1 && echo "library \"${MEDIA_LIBRARY_NAME:-Media}\": /media" || true
  fi

  if [ "${RTORRENT:-1}" != "0" ] && [ -z "${DELOS_RTORRENT:-}" ]; then
    RT=/data/rtorrent
    mkdir -p "$RT/session" "$RT/downloads"
    if [ ! -f "$RT/rtorrent.rc" ]; then
      cat > "$RT/rtorrent.rc" <<RC
# delos-dlna's built-in rtorrent (edit freely; kept across restarts).
# Torrents added on the web page download into the library you pick.
session.path.set = $RT/session/
directory.default.set = $RT/downloads
network.scgi.open_local = $RT/rpc.socket
execute.nothrow = chmod,770,$RT/rpc.socket
network.port_range.set = ${RTORRENT_PORT:-50000}-${RTORRENT_PORT:-50000}
network.port_random.set = no
dht.mode.set = auto
dht.port.set = ${RTORRENT_DHT_PORT:-6881}
protocol.pex.set = yes
trackers.use_udp.set = yes
protocol.encryption.set = allow_incoming,try_outgoing,enable_retry
throttle.max_uploads.global.set = 100
throttle.max_downloads.global.set = 300
pieces.hash.on_completion.set = no
system.umask.set = 0002
system.daemon.set = true
RC
    fi
    chown -R "$PUID:$PGID" "$RT" 2>/dev/null || true
    # keep it running (restart if it exits)
    (while true; do
       rm -f "$RT/rpc.socket" "$RT/session/rtorrent.lock"
       su-exec "$PUID:$PGID" rtorrent -n -o "import=$RT/rtorrent.rc" </dev/null >>"$RT/rtorrent.log" 2>&1
       echo "rtorrent exited ($?) — restarting in 5 s" >>"$RT/rtorrent.log"; sleep 5
     done) &
    export DELOS_RTORRENT="$RT/rpc.socket"
    for _ in $(seq 1 50); do [ -S "$RT/rpc.socket" ] && break; sleep 0.2; done
    [ -S "$RT/rpc.socket" ] && echo "rtorrent ready (peers on port ${RTORRENT_PORT:-50000})" || echo "warning: rtorrent didn't start (see /data/rtorrent/rtorrent.log)"
  fi
  shift || true
  exec su-exec "$PUID:$PGID" /usr/local/bin/delos-dlna server "$@"
  ;;
client)
  export DELOS_UI="${DELOS_UI:-0.0.0.0:8210}"
  if [ -z "${DELOS_UI_PASSWORD:-}" ]; then
    if [ ! -s /data/ui-password ]; then
      tr -dc 'A-Za-z0-9' </dev/urandom | head -c 16 > /data/ui-password
      chown "$PUID:$PGID" /data/ui-password; chmod 600 /data/ui-password
    fi
    DELOS_UI_PASSWORD="$(cat /data/ui-password)"
    export DELOS_UI_PASSWORD
    echo "settings page: http://<this machine>:${DELOS_UI##*:}  password: $DELOS_UI_PASSWORD  (any user name)"
  fi
  shift || true
  exec su-exec "$PUID:$PGID" /usr/local/bin/delos-dlna client "$@"
  ;;
esac
exec "$@"
