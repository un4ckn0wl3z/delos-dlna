<p align="center"><img src="docs/icon.png" width="96" alt=""></p>

<h1 align="center">delos-dlna</h1>

<p align="center"><b>เล่นหนัง ซีรีส์ และเพลงจาก seedbox บนทีวีเครื่องไหนก็ได้ ผ่าน DLNA ธรรมดา</b><br>
server ตัวเล็กไว้บน seedbox หรือ NAS กับ client ที่บ้าน ซึ่งสมาร์ททีวีทุกเครื่องคุยด้วยได้อยู่แล้ว</p>

<p align="center"><a href="README.md">English</a> · <a href="https://github.com/un4ckn0wl3z/delos-dlna/releases/latest">ดาวน์โหลด</a></p>

---

delos-dlna คือส่วน DLNA ของ [Delos](https://github.com/un4ckn0wl3z/delos) ที่แยกออกมาเป็นโปรแกรมของตัวเอง ไม่ต้องลงแอปบนทีวี ไม่ต้องสมัครบัญชีอะไร มีโปรแกรมเล็กๆ แค่ฝั่งละตัว

```mermaid
flowchart LR
  subgraph Seedbox / NAS
    S[delos-dlna server<br/>library · โปสเตอร์ TMDB · ผู้ใช้]
  end
  subgraph บ้าน
    C[delos-dlna client<br/>DLNA server · ไฟล์ offline · TV copy]
    TV1[📺 สมาร์ททีวี]
    TV2[🎮 เครื่องเกม / เครื่องเล่น]
  end
  S -- "ไฟล์ (byte range)<br/>หรือแปลงเสียงเป็น AC3" --> C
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
| 🎬 | **โปสเตอร์และชื่อเรื่อง** จาก TMDB (ไม่บังคับ ขอ key ได้ฟรี) หรือจาก `poster.jpg` / `folder.jpg` ข้างไฟล์ ซีรีส์จัดตามเรื่องและซีซั่น เพลงจัดตามอัลบั้มและศิลปิน |
| 😴 | **ไม่หลับระหว่างดู** เครื่องที่บ้านจะไม่ sleep ตอนทีวีกำลังเล่น ตอนดาวน์โหลด หรือตอนทำ TV copy (รวมถึงเครื่องแบบ Modern Standby อย่าง ROG Ally) |
| 🔒 | **ผู้ใช้และอุปกรณ์** client ทุกเครื่องต้อง sign in admin เห็นว่าใครกำลังดูอะไร และสั่งให้อุปกรณ์ไหน sign out ก็ได้ จำกัดให้ผู้ใช้บางคนเห็นแค่บาง library ได้ |
| 🪶 | **ไฟล์เดียวจบ** ไม่ต้องลงอะไรเพิ่มนอกจาก ffmpeg (ให้โปรแกรมโหลดให้ก็ได้) รองรับ Windows, macOS, Linux และบอร์ด ARM |

## ภาพตัวอย่าง

| client (ที่บ้าน) | ดาวน์โหลดไว้ดู offline |
|---|---|
| ![client](docs/client-tv.webp) | ![offline](docs/client-offline.webp) |
| **เชื่อมต่อกับ server** | **library บน server** |
| ![server connection](docs/client-server.webp) | ![server](docs/server-libraries.webp) |

## เริ่มใช้งาน

### 1. ฝั่ง server (seedbox / NAS)

ดาวน์โหลดไฟล์ที่ตรงกับเครื่องจากหน้า [Releases](https://github.com/un4ckn0wl3z/delos-dlna/releases/latest) แล้วรัน:

```sh
./delos-dlna server            # รอรับที่พอร์ต 8220
```

ครั้งแรกที่รัน จะมี **setup code** พิมพ์ออกมาใน log เปิด `http://<seedbox>:8220` ใส่ code นั้นแล้วสร้างบัญชี admin จากนั้น:

- **Libraries → Add a library** เลือกโฟลเดอร์ที่เก็บหนัง ซีรีส์ หรือเพลง
- **Settings** ใส่ [TMDB API key](https://www.themoviedb.org/settings/api) (ฟรี) เพื่อให้ได้โปสเตอร์และชื่อเรื่องที่ถูกต้อง (ไม่บังคับ)
- **Users & devices** เพิ่มบัญชีให้แต่ละคน (ไม่บังคับ)

server ต้องมี **ffmpeg** เพื่ออ่านข้อมูลในไฟล์และแปลงเสียง ลงผ่าน package manager หรือกด *Download ffmpeg* ในหน้าเว็บก็ได้ ถ้าจะให้รันตลอดดูตัวอย่าง [`deploy/delos-dlna-server.service`](deploy/delos-dlna-server.service) (systemd) หรือเพิ่มผู้ใช้จาก command line:

```sh
./delos-dlna server useradd ann 'รหัสผ่านดีๆ' -admin
```

> server ใช้ HTTP ธรรมดา ถ้าเปิดออกอินเทอร์เน็ต ให้ตั้ง HTTPS ไว้ข้างหน้า (Caddy, nginx หรือ reverse proxy ของ seedbox) แล้วใช้ที่อยู่ `https://` ใน client

### 2. ฝั่ง client (เครื่องที่บ้าน ต้องอยู่ในเครือข่ายเดียวกับทีวี)

ดาวน์โหลดมาแล้วดับเบิลคลิก `delos-dlna` (หรือรัน `./delos-dlna client`) หน้าตั้งค่าจะเปิดที่ **http://localhost:8210**:

1. **☁ Server** ใส่ที่อยู่ของ server ชื่อผู้ใช้และรหัสผ่าน
2. **⚙ Settings** กด *Download ffmpeg* ถ้าจะแปลงเสียงที่เครื่องนี้ ทำ TV copy หรืออ่านโฟลเดอร์ในเครื่อง
3. ที่ทีวี เปิดแอป media / DLNA แล้วเลือก **delos-dlna (ชื่อเครื่อง)**

ถ้าทีวีไม่เจอ: ทั้งสองเครื่องต้องอยู่ในเครือข่ายเดียวกัน และ firewall ต้องอนุญาต `delos-dlna` (Windows จะถามตอนเปิดครั้งแรก ให้อนุญาต *Private networks*)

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
delos-dlna server useradd NAME PASSWORD [-admin]     เพิ่มผู้ใช้
delos-dlna client [-ui 127.0.0.1:8210] [-data DIR]   DLNA server สำหรับทีวี
delos-dlna version
```

| ตัวแปรระบบ | |
|---|---|
| `DELOS_DLNA_DATA` | ที่เก็บค่าตั้ง index ไฟล์ดาวน์โหลด และ TV copy (ค่าเริ่มต้น: โฟลเดอร์ config ของผู้ใช้ `delos-dlna/server` หรือ `/client`) |
| `DELOS_FFMPEG` | ระบุ ffmpeg ตัวที่ต้องการ (ffprobe ต้องอยู่ข้างกัน) |
| `DELOS_UI_PASSWORD` | ให้อุปกรณ์อื่นเปิดหน้าตั้งค่าของ client ได้ (ใช้คู่กับ `-ui 0.0.0.0:8210`) ถ้าไม่ตั้ง จะเปิดได้แค่จากเครื่องนั้นเอง |

## รายละเอียด

<details>
<summary><b>พอร์ต</b></summary>

| | พอร์ต | |
|---|---|---|
| Server | TCP 8220 | API และหน้าเว็บ |
| Client | TCP 8210 (localhost) | หน้าตั้งค่า |
| Client | TCP 58200 (หรือพอร์ตว่างถัดไป) | DLNA: คำอธิบายอุปกรณ์ รายการไฟล์ และตัวไฟล์ |
| Client | UDP 1900 multicast | SSDP เพื่อให้ทีวีหาเจอ (ใช้ร่วมกับโปรแกรม UPnP อื่นได้) |

</details>

<details>
<summary><b>ความปลอดภัย</b></summary>

- รหัสผ่านเก็บแบบ PBKDF2-SHA256 client แต่ละเครื่องได้ token ของตัวเอง admin ยกเลิกได้ที่ *Users & devices*
- admin คนแรกสร้างได้เฉพาะคนที่มี setup code จาก log ของ server
- หน้าตั้งค่าของ client ตอบเฉพาะเครื่องตัวเอง ไม่รับคำสั่งจากเว็บไซต์อื่น (ทุกคำสั่งที่เปลี่ยนค่าต้องมี header พิเศษ) และตรวจ `Host` header กัน DNS rebinding
- ฝั่ง DLNA ไม่มีรหัสผ่าน เหมือน DLNA server ทั่วไป ทุกเครื่องในเครือข่ายบ้านดูรายการและเล่นได้ ควรใช้ในเครือข่ายที่ไว้ใจได้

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
```

</details>

<details>
<summary><b>Build จาก source</b></summary>

ใช้ Go 1.24 ขึ้นไป ไม่ต้องมี dependency อื่น:

```sh
go build -o delos-dlna .
go test ./...            # ถ้ามี ffmpeg จะรันเทสต์ end-to-end ด้วย: server + client + ทีวีจำลอง
```

</details>

## เกี่ยวกับ Delos

[Delos](https://github.com/un4ckn0wl3z/delos) คือ media server ตัวเต็ม (เว็บแอป แอปมือถือและ PC แชท watch party ดาวน์โหลด…) แอป PC ของ Delos มีฟีเจอร์ DLNA นี้อยู่ในตัว **delos-dlna** ดึงเฉพาะส่วนนั้นออกมา ทั้ง DLNA server, passthrough, การแปลงเสียงเป็น AC3, ไฟล์ offline และ TV copy แล้วจับคู่กับ server ตัวเล็กของตัวเอง สำหรับคนที่อยากดู library บนทีวีอย่างเดียว
