<p align="center"><img src="docs/icon.png" width="96" alt=""></p>

<h1 align="center">delos-dlna</h1>

<p align="center"><b>Play your seedbox's films, series and music on any TV — over plain DLNA.</b><br>
A slim media server for the seedbox or NAS, and a client at home that every smart TV already knows how to talk to.</p>

<p align="center"><a href="README.th.md">ภาษาไทย</a> · <a href="https://github.com/un4ckn0wl3z/delos-dlna/releases/latest">Download</a></p>

---

delos-dlna is the DLNA part of [Delos](https://github.com/un4ckn0wl3z/delos), on its own: no apps to install on the TV, no accounts, one small program for each end.

```mermaid
flowchart LR
  subgraph Seedbox / NAS
    S[delos-dlna server<br/>libraries · TMDB posters · users]
  end
  subgraph Home
    C[delos-dlna client<br/>DLNA server · offline files · TV copies]
    TV1[📺 Smart TV]
    TV2[🎮 Console / player]
  end
  S -- "files (byte ranges)<br/>or AC3-converted" --> C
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
| 🎬 | **Posters and titles** from TMDB (optional, free key) — or from `poster.jpg` / `folder.jpg` next to the files. Series are grouped by show and season, music by album and artist. |
| 😴 | **Stays awake.** The home computer doesn't go to sleep while a TV is watching, a download runs or a TV copy is being made (including Modern Standby handhelds like the ROG Ally). |
| 🔒 | **Users and devices.** Every client signs in; the admin sees who is watching and can sign any device out. Users can be limited to some libraries. |
| 🪶 | **One small file**, no dependencies besides ffmpeg (which it can download for you). Windows, macOS, Linux, ARM boards. |

## Screenshots

| The client (at home) | Offline downloads |
|---|---|
| ![client](docs/client-tv.webp) | ![offline](docs/client-offline.webp) |
| **Signed in to the server** | **The server's libraries** |
| ![server connection](docs/client-server.webp) | ![server](docs/server-libraries.webp) |

## Quick start

### 1. The server (seedbox / NAS)

Download the file for your system from [Releases](https://github.com/un4ckn0wl3z/delos-dlna/releases/latest) and start it:

```sh
./delos-dlna server            # listens on :8220
```

The first start prints a **setup code** in the log. Open `http://<seedbox>:8220`, enter the code and create the admin account. Then:

- **Libraries → Add a library**: pick the folder with your films, series or music.
- **Settings**: paste a free [TMDB API key](https://www.themoviedb.org/settings/api) for posters and proper titles (optional).
- **Users & devices**: add an account for each person (optional).

Needs **ffmpeg** on the server to read the files and to convert audio. Install it with your package manager, or press *Download ffmpeg* on the web page. To keep it running, see [`deploy/delos-dlna-server.service`](deploy/delos-dlna-server.service) (systemd), or add users from the command line:

```sh
./delos-dlna server useradd ann 'a-good-password' -admin
```

> The server talks plain HTTP. On the internet, put it behind HTTPS (Caddy, nginx, your seedbox's reverse proxy) and use the `https://` address in the client.

### 2. The client (a computer at home, on the same network as the TV)

Download it, then double-click `delos-dlna` (or run `./delos-dlna client`). The settings page opens at **http://localhost:8210**:

1. **☁ Server** — enter the server's address, your name and password.
2. **⚙ Settings** — *Download ffmpeg* if you want to convert on this computer, make TV copies or read local folders.
3. On the TV, open the media / DLNA app and pick **delos-dlna (your computer's name)**.

If the TV doesn't list it: both must be on the same network, and the firewall must let `delos-dlna` through (Windows asks the first time — allow *Private networks*).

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
delos-dlna server useradd NAME PASSWORD [-admin]     add a user
delos-dlna client [-ui 127.0.0.1:8210] [-data DIR]   the DLNA server for your TVs
delos-dlna version
```

| Environment | |
|---|---|
| `DELOS_DLNA_DATA` | where settings, the index, downloads and copies are kept (default: the user's config folder, `delos-dlna/server` or `/client`) |
| `DELOS_FFMPEG` | a specific ffmpeg (ffprobe next to it) |
| `DELOS_UI_PASSWORD` | lets other devices open the client's settings page (with `-ui 0.0.0.0:8210`); otherwise it only opens on that computer |

## Details

<details>
<summary><b>Ports</b></summary>

| | Port | |
|---|---|---|
| Server | TCP 8220 | the API and its web page |
| Client | TCP 8210 (localhost) | the settings page |
| Client | TCP 58200 (or the next free one) | DLNA: descriptions, browsing, the media |
| Client | UDP 1900 multicast | SSDP, so TVs find it (shared with other UPnP programs) |

</details>

<details>
<summary><b>Security</b></summary>

- Passwords are stored as PBKDF2-SHA256; each client gets its own token, which the admin can revoke (*Users & devices*).
- The first admin can only be created with the setup code printed in the server's log.
- The client's settings page answers only this computer, refuses requests from other web sites (a custom header is required for every change) and checks the `Host` header against DNS rebinding.
- The DLNA side has no password — like every DLNA server, anything on the home network can browse and play. Keep it on a trusted network.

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
```

</details>

<details>
<summary><b>Build from source</b></summary>

Go 1.24 or newer, no other dependencies:

```sh
go build -o delos-dlna .
go test ./...            # with ffmpeg installed, includes an end-to-end run: server + client + a fake TV
```

</details>

## Relation to Delos

[Delos](https://github.com/un4ckn0wl3z/delos) is the full media server (web app, phone and desktop apps, chat, watch parties, downloads…). Its desktop app has the same DLNA feature built in. **delos-dlna** takes just that part — the DLNA server, passthrough, AC3 conversion, offline files and TV copies — and pairs it with a small server of its own, for people who only want their library on the TV.
