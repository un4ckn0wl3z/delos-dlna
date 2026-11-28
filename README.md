<p align="center"><img src="docs/icon.png" width="96" alt=""></p>

<h1 align="center">delos-dlna</h1>

<p align="center"><b>Play your seedbox's films, series and music on any TV — over plain DLNA.</b><br>
A slim media server for the seedbox or NAS — or your Delos server — and a client at home that every smart TV already knows how to talk to.</p>

<p align="center"><a href="README.th.md">ภาษาไทย</a> · <a href="https://github.com/un4ckn0wl3z/delos-dlna/releases/latest">Download</a></p>

---

delos-dlna is the DLNA part of [Delos](https://github.com/un4ckn0wl3z/delos), on its own, for people who only want to watch on the TV: no apps to install on the TV, one small program for each end. Already run Delos? The client signs in to it directly.

```mermaid
flowchart LR
  subgraph Seedbox / NAS
    S[delos-dlna server<br/>libraries · TMDB posters · users]
    RT[rtorrent]
    D[or a Delos server]
  end
  RT -. "torrents into the libraries" .-> S
  subgraph Home
    C[delos-dlna client<br/>DLNA server · offline files · TV copies]
    TV1[📺 Smart TV]
    TV2[🎮 Console / player]
  end
  S -- "files (byte ranges)<br/>or AC3-converted" --> C
  D -. "same, with a Delos account" .-> C
  C -- "DLNA / UPnP" --> TV1
  C -- "DLNA / UPnP" --> TV2
```

## What it does

| | |
|---|---|
| 📺 | **Any TV, no app.** The client is a DLNA / UPnP media server, so the TV's own *Media* / *DLNA* app finds it by itself (Samsung, LG, Sony, Philips, Android TV, Xbox, PlayStation, VLC, Kodi…). |
| ☁ | **Online.** The server's libraries show up under **Online** on the TV and play straight from the seedbox through the client — nothing is stored at home. |
| 🔊 | **DTS / TrueHD fixed.** Most TVs play no sound from DTS or TrueHD over DLNA. Those files go out with the audio turned into AC3 (the video is copied, not re-encoded), and you can still seek. You choose where that happens: **on the server** (saves the home computer) or **on the client** (saves the seedbox). |
| 💾 | **Offline.** Tick films or episodes and download them to the home computer: they keep playing when the server or the internet is away. |
| ⚡ | **TV copies.** Convert ahead of time instead of while watching: the copy plays like any file, with instant seeking. Optionally for every new file automatically. |
| 📁 | **Folders at home** show up too, as Movies, TV shows and Music. |
| ▶ | **Play on TV.** Pick a film on the client's page (from a phone or a laptop) and a TV: it starts on the TV, and the page is the remote — pause, seek, volume, stop. No browsing folders with the TV remote. |
| 🧲 | **Torrents with rtorrent.** Paste a magnet link or drop a .torrent on the server's page and pick a library: rtorrent downloads it straight into that library, and it shows up on the TVs when it's finished. Seeding rules, speed limits, pause / remove / delete. |
| 🔗 | **Works with Delos.** Sign the client in to a [Delos](https://github.com/un4ckn0wl3z/delos) server with your Delos account: its libraries show up on the TV, Delos converts DTS / TrueHD, offline downloads work too. |
| ⬆ | **Updates itself** from GitHub releases, every 6 hours — never while something plays. Server and client, on/off in Settings. |
| 🎬 | **Posters and titles** from TMDB (optional, free key) — or from `poster.jpg` / `folder.jpg` next to the files. Series are grouped by show and season, music by album and artist. |
| 😴 | **Stays awake.** The home computer doesn't go to sleep while a TV is watching, a download runs or a TV copy is being made (including Modern Standby handhelds like the ROG Ally). |
| 🔒 | **Users and devices.** Every client signs in; the admin sees who is watching and can sign any device out. Users can be limited to some libraries. |
| 🪶 | **One small file**, no dependencies besides ffmpeg (which it can download for you). Windows, macOS, Linux, ARM boards. A **no-root installer** for seedboxes. |

## Screenshots

| The client (at home) | Play on TV — the page is the remote |
|---|---|
| ![client](docs/client-tv.webp) | ![play on TV](docs/client-play.webp) |
| **Torrents on the server (rtorrent)** | **Offline downloads** |
| ![torrents](docs/server-torrents.webp) | ![offline](docs/client-offline.webp) |
| **Signed in to the server** | **The server's libraries** |
| ![server connection](docs/client-server.webp) | ![server](docs/server-libraries.webp) |

## Quick start

### 1. The server (seedbox / NAS)

**One line, no root** (Linux — seedboxes, NAS, a Raspberry Pi):

```sh
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | MEDIA_ROOT=~/torrents bash
```

It puts everything in `~/delos-dlna` (the program, a static ffmpeg if there's none, and — if you say yes — a static **rtorrent**), picks a free port, creates the admin account, adds `MEDIA_ROOT` as a library, starts it and keeps it running with `crontab` (`@reboot` + a check every 5 minutes). At the end it prints the address, the admin name and the password. Running it again upgrades and keeps everything. Options: `PORT=`, `DD_USER=`, `DD_PASS=`, `INSTALL_RTORRENT=1|0`, `DD_VERSION=`.

```sh
~/delos-dlna/run.sh {start|stop|restart|status|log|version}
~/delos-dlna/run.sh useradd ann 'a-good-password' [-admin]
~/delos-dlna/run.sh libadd Series ~/torrents/tv -type tv
```

**Or with Docker** (amd64 / arm64, ffmpeg and rtorrent inside): copy [`docker-compose.yml`](docker-compose.yml), set the path to your media and run `docker compose up -d`. The admin password is in `docker compose logs delos-dlna`; `/media` becomes a library, and the built-in rtorrent is ready on the 🧲 Torrents tab (`RTORRENT=0` to leave it out, or `DELOS_RTORRENT=` to use yours). `PUID` / `PGID` decide who owns the downloaded files. Update with `docker compose pull && docker compose up -d` (the program doesn't update itself inside Docker).

```sh
docker run -d --name delos-dlna -p 8220:8220 -p 50000:50000 -p 6881:6881/udp \
  -e PUID=$(id -u) -e PGID=$(id -g) -v ./data:/data -v /path/to/media:/media ghcr.io/un4ckn0wl3z/delos-dlna
```

**Or by hand**: download the file for your system from [Releases](https://github.com/un4ckn0wl3z/delos-dlna/releases/latest) and start it:

```sh
./delos-dlna server            # listens on :8220
```

The first start prints a **setup code** in the log. Open `http://<seedbox>:8220`, enter the code and create the admin account. Then:

- **Libraries → Add a library**: pick the folder with your films, series or music.
- **Settings**: paste a free [TMDB API key](https://www.themoviedb.org/settings/api) for posters and proper titles (optional).
- **Users & devices**: add an account for each person (optional).

Needs **ffmpeg** on the server to read the files and to convert audio. Install it with your package manager, or press *Download ffmpeg* on the web page. To keep it running with systemd, see [`deploy/delos-dlna-server.service`](deploy/delos-dlna-server.service).

> The server talks plain HTTP. On the internet, put it behind HTTPS (Caddy, nginx, your seedbox's reverse proxy) and use the `https://` address in the client.

**Already have Delos?** You don't need this server: sign the client in to Delos (below).

### 2. The client (a computer at home, on the same network as the TV)

Download it, then double-click `delos-dlna` (or run `./delos-dlna client`). The settings page opens at **http://localhost:8210**:

1. **☁ Server** — enter the server's address, your name and password. A **Delos** server works the same way: its address and your Delos account.
2. **⚙ Settings** — *Download ffmpeg* if you want to convert on this computer, make TV copies or read local folders.
3. On the TV, open the media / DLNA app and pick **delos-dlna (your computer's name)**.

If the TV doesn't list it: both must be on the same network, and the firewall must let `delos-dlna` through (Windows asks the first time — allow *Private networks*).

On a Linux box at home with no screen (a NAS, a Raspberry Pi), the same installer sets up the client; its page then opens from any device at home with a password it prints:

```sh
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | ROLE=client bash
```

The client also runs in Docker on Linux (`command: client`, `network_mode: host` so TVs find it) — see the commented part of [`docker-compose.yml`](docker-compose.yml).

## On the TV

```
delos-dlna (living-room-pc)
├── Recently added        ← this computer's newest
├── Movies                ← folders + offline downloads
├── TV shows
│   └── Show → Season 1 → S01E01 · Title
├── Music → Albums / Artists / All songs
└── Online                ← the server's libraries
    ├── Films
    └── Series
```

Files whose audio needs converting are announced as *live* streams: the TV seeks by time, and the conversion restarts from where you jumped.

## Play on TV

**▶ Play on TV** on the client's page lists the TVs on the network (anything with a DLNA *renderer*: smart TVs, Android TV, consoles, many speakers) and everything there is to play — the server's libraries, folders at home and offline downloads. Pick a TV, press **▶ Play on TV** next to a film: the client tells the TV to play it from its own DLNA server (the same stream the TV would get by browsing, AC3 conversion included), and the page turns into a remote: pause / play, ±30 s, a seek bar, volume and stop.

Open the page from your phone (with `DELOS_UI_PASSWORD`, or the client installer, it opens from other devices) and it's a remote for the whole library. Some TVs only answer while their screen is on.

## Torrents (rtorrent)

The server's **🧲 Torrents** tab talks to rtorrent, like Delos does:

- **Add**: paste a magnet link (or a link to a .torrent) or pick a .torrent file, choose the library — it downloads into that library's folder.
- Files of a torrent that isn't finished are **kept out of the library**; when it finishes, the library is read again and it appears on the TVs.
- **Pause / resume / stop / start**, **Remove** (the files stay) and **Delete files** (only the torrent's own folder or file — never a library folder).
- **Seeding rules** in Settings: stop (or remove) torrents added here at a ratio or after some hours. A torrent you start again by hand is left alone.
- **Speed limits** for rtorrent as a whole.

rtorrent is found by itself (`~/.rtorrent.rc`, the usual socket places, `127.0.0.1:5000`); otherwise enter its address in **Settings → rtorrent**: a socket path, `host:port` (SCGI) or `https://user:pass@host/RPC2` (ruTorrent). No rtorrent yet? The installer can install a static one (`INSTALL_RTORRENT=1`), set up and started together with delos-dlna. The torrents tab is for admins.

## Using Delos as the server

The client signs in to a [Delos](https://github.com/un4ckn0wl3z/delos) server as well as to a delos-dlna server — it finds out which one answers. With Delos:

- Every library your Delos account can see shows up under **Online**, with Delos's titles and posters.
- The audio tracks of each film are read once (Delos's `/api/probe`) and remembered, so DTS / TrueHD films are converted — by Delos (video copied, AC3) or on the client, as you choose.
- **Offline** downloads work if your Delos account may save files for offline use (a Delos admin turns that on).
- Delos tokens last 30 days; the client keeps your password (in its settings file, readable only by you) to sign in again before that.

## How the audio conversion works

| Where | How it plays | Uses | Good for |
|---|---|---|---|
| **On the server** (default) | The server sends the film with AC3 audio, the client passes it to the TV. | The seedbox's CPU (light: video is copied) and one disk read per viewer. | A weak home computer. |
| **On the client** | The client reads the original from the server and converts it. | The home computer's CPU. | A busy or shared seedbox. |
| **TV copy** | Converted once ahead of time, kept on the home computer. | Disk space at home (about the size of the original). | Films you'll watch, instant seeking, no live work. |

Which codecs count as "the TV can't play" is up to you in **⚙ Settings** (DTS and TrueHD by default; add E-AC3, FLAC or Opus if your TV needs it).

## Command line

```
delos-dlna server [-addr :8220] [-data DIR]          the media server
delos-dlna server useradd NAME PASSWORD [-admin]     add a user (also while the server runs)
delos-dlna server libadd NAME FOLDER [-type auto]    add a library (auto | movies | tv | music)
delos-dlna client [-ui 127.0.0.1:8210] [-data DIR]   the DLNA server for your TVs
delos-dlna version
```

| Environment | |
|---|---|
| `DELOS_DLNA_DATA` | where settings, the index, downloads and copies are kept (default: the user's config folder, `delos-dlna/server` or `/client`) |
| `DELOS_FFMPEG` | a specific ffmpeg (ffprobe next to it) |
| `DELOS_UI_PASSWORD` | lets other devices open the client's settings page (with `-ui 0.0.0.0:8210`); otherwise it only opens on that computer |
| `DELOS_ADDR` / `DELOS_UI` | the server's address / the client's settings page address |
| `DELOS_RTORRENT` | the server's rtorrent (socket path, `host:port`, `http(s)://…/RPC2`) when it isn't set on the page |
| `DELOS_DLNA_UPDATE_REPO` | take updates from a fork (`owner/repo`) |

## Details

<details>
<summary><b>Ports</b></summary>

| | Port | |
|---|---|---|
| Server | TCP 8220 | the API and its web page |
| Client | TCP 8210 (localhost) | the settings page |
| Client | TCP 58200 (or the next free one) | DLNA: descriptions, browsing, the media |
| Client | UDP 1900 multicast | SSDP, so TVs find it (shared with other UPnP programs) — and to find TVs for *Play on TV* |

</details>

<details>
<summary><b>Security</b></summary>

- Passwords are stored as PBKDF2-SHA256; each client gets its own token, which the admin can revoke (*Users & devices*).
- The first admin can only be created with the setup code printed in the server's log.
- The client's settings page answers only this computer, refuses requests from other web sites (a custom header is required for every change) and checks the `Host` header against DNS rebinding.
- The DLNA side has no password — like every DLNA server, anything on the home network can browse and play. Keep it on a trusted network.
- *Play on TV* only reads a TV's description from the address that answered the search, and only talks to control addresses on that same TV.
- Updates are checked against the release's `SHA256SUMS` before the program is replaced; the previous one is kept as `delos-dlna.old`.
- Signed in to Delos, the client keeps the Delos password in `client.json` (mode 0600) to renew the token. Posters on the web never get the server's token.

</details>

<details>
<summary><b>The server's API</b></summary>

```
POST /api/login {name,password,device}     → {token, name, admin}   (Authorization: Bearer <token> afterwards)
GET  /api/library                          → {libraries, items[]}   (title, kind, show/season/episode, audio tracks…)
GET  /api/stream/<id>.<ext>                the file, with byte ranges
GET  /api/convert/<id>.mkv?ss=&a=&ch=      live Matroska, video copied, audio track a → AC3, from ss seconds
GET  /api/art/<id>                         poster / cover
GET  /api/admin/status · POST /api/admin/libraries · /api/admin/users · /api/admin/settings · /api/admin/scan
GET  /api/admin/torrents · POST /api/admin/torrents {magnet | file, lib} · POST /api/admin/torrents/<hash> {action}
GET  /api/admin/update · POST /api/admin/update/check · /api/admin/update/install
```

</details>

<details>
<summary><b>Build from source</b></summary>

Go 1.24 or newer, no other dependencies:

```sh
go build -o delos-dlna .
go test ./...            # with ffmpeg installed, includes end-to-end runs: server + client + a fake TV,
                         # a stand-in Delos, a TV to play to, and (with rtorrent installed) real torrents
```

</details>

## Relation to Delos

[Delos](https://github.com/un4ckn0wl3z/delos) is the full media server (web app, phone and desktop apps, chat, watch parties, downloads…). Its desktop app has the same DLNA feature built in. **delos-dlna** takes just that part — the DLNA server, passthrough, AC3 conversion, offline files and TV copies — adds *Play on TV*, and pairs it with a small server of its own (with rtorrent, like Delos), for people who only want their library on the TV. The client also works with a Delos server, so you can use both.
