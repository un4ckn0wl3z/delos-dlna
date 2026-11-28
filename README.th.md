<p align="center"><img src="docs/icon.png" width="96" alt=""></p>

<h1 align="center">delos-dlna</h1>

<p align="center"><b>เล่นหนัง ซีรีส์ และเพลงจาก seedbox บนทีวีเครื่องไหนก็ได้ ผ่าน DLNA ธรรมดา</b><br>
server ตัวเล็กไว้บน seedbox หรือ NAS (หรือใช้ Delos server ที่มีอยู่) กับ client ที่บ้าน ซึ่งสมาร์ททีวีทุกเครื่องคุยด้วยได้อยู่แล้ว</p>

<p align="center"><a href="README.md">English</a> · <a href="https://github.com/un4ckn0wl3z/delos-dlna/releases/latest">ดาวน์โหลด</a></p>

---

delos-dlna คือส่วน DLNA ของ [Delos](https://github.com/un4ckn0wl3z/delos) ที่แยกออกมาเป็นโปรแกรมของตัวเอง สำหรับคนที่อยากดูบนทีวีอย่างเดียว ไม่ต้องลงแอปบนทีวี มีโปรแกรมเล็กๆ แค่ฝั่งละตัว ถ้ามี Delos อยู่แล้ว client ก็ sign in เข้า Delos ได้เลย

```mermaid
flowchart LR
  subgraph Seedbox / NAS
    S[delos-dlna server<br/>library · โปสเตอร์ TMDB · ผู้ใช้]
    RT[rtorrent]
    D[หรือ Delos server]
  end
  RT -. "โหลด torrent ลง library" .-> S
  subgraph บ้าน
    C[delos-dlna client<br/>DLNA server · ไฟล์ offline · TV copy]
    TV1[📺 สมาร์ททีวี]
    TV2[🎮 เครื่องเกม / เครื่องเล่น]
  end
  S -- "ไฟล์ (byte range)<br/>หรือแปลงเสียงเป็น AC3" --> C
  D -. "เหมือนกัน ใช้บัญชี Delos" .-> C
  C -- "DLNA / UPnP" --> TV1
  C -- "DLNA / UPnP" --> TV2
```

## ทำอะไรได้บ้าง

| | |
|---|---|
| 📺 | **ทีวีเครื่องไหนก็ได้ ไม่ต้องลงแอป** client เป็น DLNA / UPnP media server แอป *Media* / *DLNA* ที่มากับทีวีจะเจอเอง (Samsung, LG, Sony, Philips, Android TV, Xbox, PlayStation, VLC, Kodi…) |
| ☁ | **Online** library บน server ขึ้นอยู่ในโฟลเดอร์ **Online** บนทีวี เล่นตรงจาก seedbox ผ่าน client ไม่ต้องเก็บไฟล์ไว้ที่บ้าน |
| 🔊 | **แก้ปัญหา DTS / TrueHD** ทีวีส่วนใหญ่เล่นเสียง DTS หรือ TrueHD ผ่าน DLNA ไม่ได้ ไฟล์พวกนี้จะถูกแปลงเสียงเป็น AC3 ก่อนส่ง (ภาพไม่ถูกแปลง ใช้ของเดิม) และยังเลื่อนเวลาได้ เลือกได้ว่าจะแปลง **ที่ server** (ประหยัดเครื่องที่บ้าน) หรือ **ที่ client** (ประหยัด seedbox) |
| 💾 | **Offline** ติ๊กเลือกหนังหรือตอนที่ต้องการแล้วดาวน์โหลดมาเก็บที่เครื่องที่บ้าน ดูได้แม้ server หรือเน็ตจะล่ม |
| ⚡ | **TV copy** แปลงไว้ล่วงหน้าแทนการแปลงตอนดู ไฟล์ที่แปลงแล้วเล่นได้เหมือนไฟล์ปกติ เลื่อนเวลาได้ทันที จะตั้งให้ทำเองทุกไฟล์ใหม่ก็ได้ |
| 📁 | **โฟลเดอร์ในเครื่องที่บ้าน** ขึ้นบนทีวีด้วย แยกเป็น Movies, TV shows และ Music |
| ▶ | **Play on TV** เลือกหนังในหน้าของ client (จากมือถือหรือโน้ตบุ๊ก) แล้วเลือกทีวี หนังจะเริ่มเล่นบนทีวี และหน้าเว็บกลายเป็นรีโมท หยุด เลื่อน ปรับเสียง ปิด ไม่ต้องไล่โฟลเดอร์ด้วยรีโมททีวี |
| 🧲 | **Torrent ผ่าน rtorrent** วาง magnet link หรือเลือกไฟล์ .torrent ในหน้าของ server แล้วเลือก library rtorrent จะโหลดลงโฟลเดอร์ของ library นั้นเลย โหลดเสร็จก็ขึ้นบนทีวี มีกฎหยุด seed จำกัดความเร็ว หยุด / ลบ / ลบไฟล์ |
| 🔗 | **ใช้กับ Delos ได้** sign in client เข้า [Delos](https://github.com/un4ckn0wl3z/delos) server ด้วยบัญชี Delos library ของ Delos จะขึ้นบนทีวี Delos แปลง DTS / TrueHD ให้ และดาวน์โหลดไว้ดู offline ได้ |
| ⬆ | **อัปเดตตัวเอง** จาก GitHub releases ทุก 6 ชั่วโมง ไม่อัปเดตตอนกำลังเล่นอยู่ ทั้ง server และ client เปิดปิดได้ที่ Settings |
| 🎬 | **โปสเตอร์และชื่อเรื่อง** จาก TMDB (ไม่บังคับ ขอ key ได้ฟรี) หรือจาก `poster.jpg` / `folder.jpg` ข้างไฟล์ ซีรีส์จัดตามเรื่องและซีซั่น เพลงจัดตามอัลบั้มและศิลปิน |
| 😴 | **ไม่หลับระหว่างดู** เครื่องที่บ้านจะไม่ sleep ตอนทีวีกำลังเล่น ตอนดาวน์โหลด หรือตอนทำ TV copy (รวมถึงเครื่องแบบ Modern Standby อย่าง ROG Ally) |
| 🔒 | **ผู้ใช้และอุปกรณ์** client ทุกเครื่องต้อง sign in admin เห็นว่าใครกำลังดูอะไร และสั่งให้อุปกรณ์ไหน sign out ก็ได้ จำกัดให้ผู้ใช้บางคนเห็นแค่บาง library ได้ |
| 🪶 | **ไฟล์เดียวจบ** ไม่ต้องลงอะไรเพิ่มนอกจาก ffmpeg (ให้โปรแกรมโหลดให้ก็ได้) รองรับ Windows, macOS, Linux และบอร์ด ARM มี **ตัวติดตั้งแบบไม่ใช้ root** สำหรับ seedbox |

## ภาพตัวอย่าง

| client (ที่บ้าน) | Play on TV — หน้าเว็บเป็นรีโมท |
|---|---|
| ![client](docs/client-tv.webp) | ![play on TV](docs/client-play.webp) |
| **Torrent บน server (rtorrent)** | **ดาวน์โหลดไว้ดู offline** |
| ![torrents](docs/server-torrents.webp) | ![offline](docs/client-offline.webp) |
| **เชื่อมต่อกับ server** | **library บน server** |
| ![server connection](docs/client-server.webp) | ![server](docs/server-libraries.webp) |

## เริ่มใช้งาน

### 1. ฝั่ง server (seedbox / NAS)

**บรรทัดเดียว ไม่ต้องใช้ root** (Linux: seedbox, NAS, Raspberry Pi):

```sh
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | MEDIA_ROOT=~/torrents bash
```

ตัวติดตั้งจะ:
- ลงทุกอย่างไว้ใน `~/delos-dlna`: ตัวโปรแกรม, ffmpeg แบบ static (ถ้าเครื่องยังไม่มี) และ **rtorrent** แบบ static (ถ้าตอบว่าเอา)
- หาพอร์ตว่าง สร้างบัญชี admin และเพิ่ม `MEDIA_ROOT` เป็น library
- เปิดโปรแกรม แล้วตั้ง `crontab` ให้รันตลอด (`@reboot` และเช็คทุก 5 นาที)

ตอนจบจะพิมพ์ที่อยู่ ชื่อ admin และรหัสผ่านให้ รันซ้ำเมื่อไหร่ก็เป็นการอัปเกรด ค่าที่ตั้งไว้ยังอยู่ครบ ตัวเลือกที่ใช้ได้: `PORT=`, `DD_USER=`, `DD_PASS=`, `INSTALL_RTORRENT=1|0`, `DD_VERSION=`

```sh
~/delos-dlna/run.sh {start|stop|restart|status|log|version}
~/delos-dlna/run.sh useradd ann 'รหัสผ่านดีๆ' [-admin]
~/delos-dlna/run.sh libadd Series ~/torrents/tv -type tv
```

**หรือใช้ Docker** (amd64 / arm64 มี ffmpeg และ rtorrent ในตัว):

1. ก๊อป [`docker-compose.yml`](docker-compose.yml) มา แล้วแก้ path ให้ชี้ไปที่โฟลเดอร์หนัง
2. รัน `docker compose up -d`
3. ดูรหัสผ่าน admin ได้จาก `docker compose logs delos-dlna`

สิ่งที่ได้หลังเปิดครั้งแรก:
- `/media` จะกลายเป็น library ให้เอง
- rtorrent ในตัวพร้อมใช้ที่แท็บ 🧲 Torrents (ใส่ `RTORRENT=0` ถ้าไม่เอา หรือ `DELOS_RTORRENT=` ถ้าจะใช้ rtorrent ที่มีอยู่แล้ว)
- `PUID` / `PGID` ใช้กำหนดว่าไฟล์ที่โหลดมาเป็นของ user ไหน

อัปเดตด้วย `docker compose pull && docker compose up -d` (ใน Docker โปรแกรมจะไม่อัปเดตตัวเอง)

```sh
docker run -d --name delos-dlna -p 8220:8220 -p 50000:50000 -p 6881:6881/udp \
  -e PUID=$(id -u) -e PGID=$(id -g) -v ./data:/data -v /path/to/media:/media ghcr.io/un4ckn0wl3z/delos-dlna
```

**หรือลงเอง** ดาวน์โหลดไฟล์ที่ตรงกับเครื่องจากหน้า [Releases](https://github.com/un4ckn0wl3z/delos-dlna/releases/latest) แล้วรัน:

```sh
./delos-dlna server            # รอรับที่พอร์ต 8220
```

ครั้งแรกที่รัน จะมี **setup code** พิมพ์ออกมาใน log เปิด `http://<seedbox>:8220` ใส่ code นั้นแล้วสร้างบัญชี admin จากนั้น:

- **Libraries → Add a library** เลือกโฟลเดอร์ที่เก็บหนัง ซีรีส์ หรือเพลง
- **Settings** ใส่ [TMDB API key](https://www.themoviedb.org/settings/api) (ฟรี) เพื่อให้ได้โปสเตอร์และชื่อเรื่องที่ถูกต้อง (ไม่บังคับ)
- **Users & devices** เพิ่มบัญชีให้แต่ละคน (ไม่บังคับ)

server ต้องมี **ffmpeg** เพื่ออ่านข้อมูลในไฟล์และแปลงเสียง ลงผ่าน package manager หรือกด *Download ffmpeg* ในหน้าเว็บก็ได้ ถ้าจะใช้ systemd ดูตัวอย่าง [`deploy/delos-dlna-server.service`](deploy/delos-dlna-server.service)

> server ใช้ HTTP ธรรมดา ถ้าเปิดออกอินเทอร์เน็ต ให้ตั้ง HTTPS ไว้ข้างหน้า (Caddy, nginx หรือ reverse proxy ของ seedbox) แล้วใช้ที่อยู่ `https://` ใน client

**มี Delos อยู่แล้ว?** ไม่ต้องลง server ตัวนี้ ให้ sign in client เข้า Delos ได้เลย (ดูข้างล่าง)

### 2. ฝั่ง client (เครื่องที่บ้าน ต้องอยู่ในเครือข่ายเดียวกับทีวี)

ดาวน์โหลดมาแล้วดับเบิลคลิก `delos-dlna` (หรือรัน `./delos-dlna client`) หน้าตั้งค่าจะเปิดที่ **http://localhost:8210**:

1. **☁ Server** ใส่ที่อยู่ของ server ชื่อผู้ใช้และรหัสผ่าน ถ้าเป็น **Delos** ก็ใส่แบบเดียวกัน คือที่อยู่ของ Delos กับบัญชี Delos
2. **⚙ Settings** กด *Download ffmpeg* ถ้าจะแปลงเสียงที่เครื่องนี้ ทำ TV copy หรืออ่านโฟลเดอร์ในเครื่อง
3. ที่ทีวี เปิดแอป media / DLNA แล้วเลือก **delos-dlna (ชื่อเครื่อง)**

ถ้าทีวีไม่เจอ: ทั้งสองเครื่องต้องอยู่ในเครือข่ายเดียวกัน และ firewall ต้องอนุญาต `delos-dlna` (Windows จะถามตอนเปิดครั้งแรก ให้อนุญาต *Private networks*)

ถ้าจะใช้เครื่อง Linux ที่บ้านแบบไม่มีจอ (NAS, Raspberry Pi) ใช้ตัวติดตั้งเดียวกันลง client ได้ หน้าตั้งค่าจะเปิดจากอุปกรณ์ไหนในบ้านก็ได้ ใช้รหัสผ่านที่ตัวติดตั้งพิมพ์ให้:

```sh
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-dlna/main/deploy/install.sh | ROLE=client bash
```

client รันใน Docker บน Linux ได้ด้วย (`command: client` และ `network_mode: host` เพื่อให้ทีวีหาเจอ) ดูส่วนที่ comment ไว้ใน [`docker-compose.yml`](docker-compose.yml)

## บนทีวีจะเห็นอะไร

```
delos-dlna (living-room-pc)
├── Recently added        ← ไฟล์ล่าสุดในเครื่องนี้
├── Movies                ← โฟลเดอร์ในเครื่อง + ไฟล์ offline
├── TV shows
│   └── เรื่อง → Season 1 → S01E01 · ชื่อตอน
├── Music → Albums / Artists / All songs
└── Online                ← library บน server
    ├── Films
    └── Series
```

ไฟล์ที่ต้องแปลงเสียงจะถูกประกาศเป็น *live* stream ทีวีจะเลื่อนเวลาเป็นวินาที แล้วการแปลงจะเริ่มใหม่จากจุดที่กระโดดไป

## Play on TV

แท็บ **▶ Play on TV** ในหน้าของ client แสดงทีวีในเครือข่าย คือทุกอย่างที่เป็น DLNA *renderer* เช่น สมาร์ททีวี, Android TV, เครื่องเกม และลำโพงหลายรุ่น พร้อมรายการทุกอย่างที่เล่นได้ ทั้ง library บน server, โฟลเดอร์ในเครื่อง และไฟล์ offline

วิธีใช้: เลือกทีวี แล้วกด **▶ Play on TV** ข้างหนังเรื่องที่ต้องการ
- client จะสั่งให้ทีวีเล่นจาก DLNA server ของตัวเอง เป็น stream เดียวกับที่ทีวีได้ตอนเปิดหาเอง รวมการแปลงเสียงเป็น AC3 ด้วย
- หน้าเว็บจะกลายเป็นรีโมท: หยุด/เล่น, ±30 วินาที, แถบเลื่อนเวลา, ปรับเสียง และปิด

เปิดหน้านี้จากมือถือได้ (ตั้ง `DELOS_UI_PASSWORD` หรือลงด้วยตัวติดตั้ง client แล้วจะเปิดจากอุปกรณ์อื่นได้) ก็จะได้รีโมทของทั้ง library ทีวีบางรุ่นจะตอบเฉพาะตอนที่หน้าจอเปิดอยู่

## Torrent (rtorrent)

แท็บ **🧲 Torrents** บน server คุยกับ rtorrent ได้แบบเดียวกับ Delos:

- **เพิ่ม** วาง magnet link (หรือลิงก์ไฟล์ .torrent) หรือเลือกไฟล์ .torrent แล้วเลือก library ไฟล์จะโหลดลงโฟลเดอร์ของ library นั้น
- ไฟล์ของ torrent ที่ยังโหลดไม่เสร็จ **จะไม่ขึ้นใน library** พอโหลดเสร็จจะอ่าน library ใหม่แล้วขึ้นบนทีวีเอง
- **หยุดชั่วคราว / ต่อ / หยุด / เริ่ม**, **Remove** (เก็บไฟล์ไว้) และ **Delete files** (ลบเฉพาะโฟลเดอร์หรือไฟล์ของ torrent นั้น ไม่มีทางลบโฟลเดอร์ library)
- **กฎหยุด seed** ที่ Settings: หยุด (หรือเอาออก) torrent ที่เพิ่มจากที่นี่เมื่อถึง ratio หรือครบจำนวนชั่วโมงที่ตั้งไว้ ถ้ากดเริ่มใหม่เองจะไม่ถูกหยุดซ้ำ
- **จำกัดความเร็ว** ของ rtorrent ทั้งหมด

server จะหา rtorrent เองจาก `~/.rtorrent.rc`, ตำแหน่ง socket ที่ใช้กันทั่วไป และ `127.0.0.1:5000` ถ้าหาไม่เจอ ให้ใส่ที่อยู่ที่ **Settings → rtorrent** เป็น socket path, `host:port` (SCGI) หรือ `https://user:pass@host/RPC2` (ruTorrent) ก็ได้

ถ้ายังไม่มี rtorrent ตัวติดตั้งลงแบบ static ให้ได้ (`INSTALL_RTORRENT=1`) โดยตั้งค่าและเปิดพร้อมกับ delos-dlna ให้เลย แท็บ torrent ใช้ได้เฉพาะ admin

## ใช้ Delos เป็น server

client sign in เข้า [Delos](https://github.com/un4ckn0wl3z/delos) server ได้เหมือนกับ delos-dlna server โดยจะดูเองว่าที่อยู่นั้นเป็น server แบบไหน ถ้าเป็น Delos:

- ทุก library ที่บัญชี Delos ของคุณเห็นจะขึ้นใน **Online** พร้อมชื่อเรื่องและโปสเตอร์จาก Delos
- อ่านแทร็กเสียงของหนังแต่ละเรื่องครั้งเดียว (ผ่าน `/api/probe` ของ Delos) แล้วจำไว้ หนัง DTS / TrueHD จึงถูกแปลงได้ จะให้ Delos แปลง (ภาพเดิม เสียง AC3) หรือแปลงที่ client ก็เลือกได้
- ดาวน์โหลด **offline** ได้ ถ้าบัญชี Delos ได้รับสิทธิ์เก็บไฟล์ offline (admin ของ Delos เป็นคนเปิดให้)
- token ของ Delos มีอายุ 30 วัน client จะเก็บรหัสผ่านไว้ในไฟล์ตั้งค่าที่มีแค่คุณอ่านได้ เพื่อ sign in ใหม่ก่อน token หมดอายุ

## การแปลงเสียงทำงานยังไง

| แปลงที่ | เล่นยังไง | ใช้อะไร | เหมาะกับ |
|---|---|---|---|
| **server** (ค่าเริ่มต้น) | server ส่งหนังที่เสียงเป็น AC3 แล้ว client ส่งต่อให้ทีวี | CPU ของ seedbox (เบา เพราะภาพไม่ถูกแปลง) และอ่านดิสก์หนึ่งรอบต่อคนดู | เครื่องที่บ้านสเปกต่ำ |
| **client** | client อ่านไฟล์ต้นฉบับจาก server แล้วแปลงเอง | CPU ของเครื่องที่บ้าน | seedbox ที่งานเยอะหรือใช้ร่วมกับคนอื่น |
| **TV copy** | แปลงไว้ล่วงหน้าครั้งเดียว เก็บไว้ที่เครื่องที่บ้าน | พื้นที่ดิสก์ที่บ้าน (ประมาณขนาดไฟล์ต้นฉบับ) | หนังที่ตั้งใจจะดู เลื่อนเวลาได้ทันที ไม่ต้องแปลงตอนดู |

เลือกได้เองว่า codec ไหนนับว่า "ทีวีเล่นไม่ได้" ที่ **⚙ Settings** (ค่าเริ่มต้นคือ DTS กับ TrueHD เพิ่ม E-AC3, FLAC หรือ Opus ได้ถ้าทีวีต้องการ)

## Command line

```
delos-dlna server [-addr :8220] [-data DIR]          media server
delos-dlna server useradd NAME PASSWORD [-admin]     เพิ่มผู้ใช้ (ทำตอน server รันอยู่ก็ได้)
delos-dlna server libadd NAME FOLDER [-type auto]    เพิ่ม library (auto | movies | tv | music)
delos-dlna client [-ui 127.0.0.1:8210] [-data DIR]   DLNA server สำหรับทีวี
delos-dlna version
```

| ตัวแปรระบบ | |
|---|---|
| `DELOS_DLNA_DATA` | ที่เก็บค่าตั้ง index ไฟล์ดาวน์โหลด และ TV copy (ค่าเริ่มต้น: โฟลเดอร์ config ของผู้ใช้ `delos-dlna/server` หรือ `/client`) |
| `DELOS_FFMPEG` | ระบุ ffmpeg ตัวที่ต้องการ (ffprobe ต้องอยู่ข้างกัน) |
| `DELOS_UI_PASSWORD` | ให้อุปกรณ์อื่นเปิดหน้าตั้งค่าของ client ได้ (ใช้คู่กับ `-ui 0.0.0.0:8210`) ถ้าไม่ตั้ง จะเปิดได้แค่จากเครื่องนั้นเอง |
| `DELOS_ADDR` / `DELOS_UI` | ที่อยู่ของ server / ที่อยู่หน้าตั้งค่าของ client |
| `DELOS_RTORRENT` | rtorrent ของ server (socket path, `host:port`, `http(s)://…/RPC2`) ถ้าไม่ได้ตั้งในหน้าเว็บ |
| `DELOS_DLNA_UPDATE_REPO` | รับอัปเดตจาก fork (`owner/repo`) |

## รายละเอียด

<details>
<summary><b>พอร์ต</b></summary>

| | พอร์ต | |
|---|---|---|
| Server | TCP 8220 | API และหน้าเว็บ |
| Client | TCP 8210 (localhost) | หน้าตั้งค่า |
| Client | TCP 58200 (หรือพอร์ตว่างถัดไป) | DLNA: คำอธิบายอุปกรณ์ รายการไฟล์ และตัวไฟล์ |
| Client | UDP 1900 multicast | SSDP เพื่อให้ทีวีหาเจอ (ใช้ร่วมกับโปรแกรม UPnP อื่นได้) และใช้หาทีวีสำหรับ *Play on TV* |

</details>

<details>
<summary><b>ความปลอดภัย</b></summary>

- รหัสผ่านเก็บแบบ PBKDF2-SHA256 client แต่ละเครื่องได้ token ของตัวเอง admin ยกเลิกได้ที่ *Users & devices*
- admin คนแรกสร้างได้เฉพาะคนที่มี setup code จาก log ของ server
- หน้าตั้งค่าของ client ตอบเฉพาะเครื่องตัวเอง ไม่รับคำสั่งจากเว็บไซต์อื่น (ทุกคำสั่งที่เปลี่ยนค่าต้องมี header พิเศษ) และตรวจ `Host` header กัน DNS rebinding
- ฝั่ง DLNA ไม่มีรหัสผ่าน เหมือน DLNA server ทั่วไป ทุกเครื่องในเครือข่ายบ้านดูรายการและเล่นได้ ควรใช้ในเครือข่ายที่ไว้ใจได้
- *Play on TV* อ่านคำอธิบายอุปกรณ์เฉพาะจากที่อยู่ที่ตอบการค้นหามา และส่งคำสั่งเฉพาะไปที่ทีวีเครื่องนั้น
- ก่อนเปลี่ยนตัวโปรแกรมตอนอัปเดต จะตรวจกับ `SHA256SUMS` ของ release ทุกครั้ง ตัวเก่าเก็บไว้เป็น `delos-dlna.old`
- ตอน sign in เข้า Delos client จะเก็บรหัสผ่าน Delos ไว้ใน `client.json` (สิทธิ์ 0600) เพื่อต่ออายุ token โปสเตอร์ที่อยู่บนเว็บภายนอกจะไม่ได้รับ token ของ server

</details>

<details>
<summary><b>API ของ server</b></summary>

```
POST /api/login {name,password,device}     → {token, name, admin}   (หลังจากนั้นส่ง Authorization: Bearer <token>)
GET  /api/library                          → {libraries, items[]}   (ชื่อเรื่อง ประเภท เรื่อง/ซีซั่น/ตอน แทร็กเสียง…)
GET  /api/stream/<id>.<ext>                ตัวไฟล์ รองรับ byte range
GET  /api/convert/<id>.mkv?ss=&a=&ch=      live Matroska ภาพเดิม แทร็กเสียง a เป็น AC3 เริ่มที่วินาที ss
GET  /api/art/<id>                         โปสเตอร์ / ปกอัลบั้ม
GET  /api/admin/status · POST /api/admin/libraries · /api/admin/users · /api/admin/settings · /api/admin/scan
GET  /api/admin/torrents · POST /api/admin/torrents {magnet | file, lib} · POST /api/admin/torrents/<hash> {action}
GET  /api/admin/update · POST /api/admin/update/check · /api/admin/update/install
```

</details>

<details>
<summary><b>Build จาก source</b></summary>

ใช้ Go 1.24 ขึ้นไป ไม่ต้องมี dependency อื่น:

```sh
go build -o delos-dlna .
go test ./...            # ถ้ามี ffmpeg จะรันเทสต์ end-to-end ด้วย: server + client + ทีวีจำลอง,
                         # Delos จำลอง, ทีวีสำหรับ Play on TV และ (ถ้ามี rtorrent) torrent จริง
```

</details>

## เกี่ยวกับ Delos

[Delos](https://github.com/un4ckn0wl3z/delos) คือ media server ตัวเต็ม (เว็บแอป แอปมือถือและ PC แชท watch party ดาวน์โหลด…) แอป PC ของ Delos มีฟีเจอร์ DLNA นี้อยู่ในตัว **delos-dlna** ดึงเฉพาะส่วนนั้นออกมา ทั้ง DLNA server, passthrough, การแปลงเสียงเป็น AC3, ไฟล์ offline และ TV copy เพิ่ม *Play on TV* แล้วจับคู่กับ server ตัวเล็กของตัวเอง (ต่อ rtorrent ได้แบบ Delos) สำหรับคนที่อยากดู library บนทีวีอย่างเดียว client ยังใช้กับ Delos server ได้ด้วย จะใช้ทั้งสองอย่างคู่กันก็ได้
