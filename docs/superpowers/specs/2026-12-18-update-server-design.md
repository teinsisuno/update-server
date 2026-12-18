# Rancangan: Server Update Aplikasi Self-Hosted

Tanggal: 2026-12-18

## Tujuan dan Alasan

Pemilik punya banyak aplikasi buatan sendiri (sekitar 60% Windows, 30% Android
dan web, 10% Linux). Saat ini belum ada tempat terpusat untuk merilis versi baru
dan membuat aplikasi menampilkan tombol update. Kebutuhannya: satu server
update yang berjalan di komputer Windows 10 ini, port lokal **5454**, bisa
dipasang Cloudflare Tunnel ke domain sendiri, dan punya panel untuk mengatur
aplikasi mana saja yang menjadi sumber update.

Perilaku yang diinginkan meniru VS Code desktop: aplikasi mengecek versi saat
startup dan berkala, mengunduh file update di latar belakang tanpa mengganggu
user, lalu menampilkan tombol **"Restart untuk Update"** yang saat diklik
memasang versi baru dan membuka ulang aplikasi.

## Tujuan

- Server Go tunggal (`updateserver.exe`) yang listen di port 5454.
- Panel admin web untuk menambah/mengubah aplikasi, mengunggah rilis per
  platform, mengatur rilis mana yang aktif/latest, serta menonaktifkan aplikasi
  sebagai sumber update.
- API update untuk klien: cek versi terbaru, unduh file rilis, dan (untuk web)
  menyajikan file build web langsung dari server.
- Klien memeriksa versi dengan API key per aplikasi, mengunduh & memverifikasi
  SHA-256 di latar belakang, lalu memasang saat user klik tombol update.
- Paket Go `updateclient` untuk aplikasi Go (Windows/Linux) plus contoh
  pemanggilan API untuk Android dan web.
- Bisa diakses lewat Cloudflare Tunnel tanpa mengubah server.

## Bukan Tujuan

- Update diferensial/delta, code signing, rollout bertahap, channel beta.
- Multi-admin, manajemen user, atau SSO.
- Memasang APK secara otomatis di Android (butuh persetujuan user — tombol
  Update mengunduh APK lalu membuka dialog pemasangan).
- Menghosting backend untuk aplikasi web; yang dihosting hanya file statis
  hasil build.
- Auto-update untuk aplikasi yang tidak memanggil API server ini.

## Batasan

- Host: Windows 10 Pro, Go 1.27.1 sudah terpasang, `cloudflared` sudah
  terpasang, port 5454 kosong.
- Satu proses server, tanpa dependensi eksternal yang perlu diinstal terpisah
  (database SQLite pure-Go via `modernc.org/sqlite`, UI di-embed di binary).
- Semua state disimpan di direktori `data/` di sebelah binary.

## Pendekatan yang Dipertimbangkan

1. **Server update khusus (Go + panel web + API)** — dipilih.
   Semua kebutuhan (kelola banyak aplikasi, aktif/nonaktif, multi-platform,
   tombol update ala VS Code) ada di satu tempat; ringan; jalan di LAN maupun
   lewat tunnel.
2. **Gitea Releases di belakang Caddy** — tidak dipilih: tidak ada konsep
   "aplikasi mana yang jadi sumber update", lebih berat, klien tetap harus
   dibuat sendiri.
3. **Folder statis + manifest JSON manual** — tidak dipilih: tidak ada panel
   untuk mengatur aplikasi/rilis dan rawan salah edit.

Klien juga dibahas: perilaku "unduh di latar belakang lalu Restart untuk
Update" dipilih user, meniru VS Code.

## Keputusan Rancangan

### Struktur Proyek

```
D:\update-server\
  cmd\updateserver\main.go
  internal\
    config\      konfigurasi & flag/env
    store\       SQLite: apps, releases, settings
    auth\        login admin, session cookie, API key
    update\      logika cek versi, semver, upload file, web deploy
    httpapi\     handler API publik + handler admin
  pkg\updateclient\   paket klien Go untuk aplikasi Go
  web\           template HTML + CSS/JS panel admin (go:embed)
  docs\
  data\          runtime: update.db, files\, web\ (gitignored)
```

### Konfigurasi

Disimpan di `config.json` (opsional; default masuk akal) dan bisa ditimpa
flag/env:

- `listen_addr` — default `127.0.0.1:5454` (aman untuk Cloudflare Tunnel yang
  berjalan di PC yang sama). Set ke `0.0.0.0:5454` bila klien LAN perlu akses
  langsung tanpa tunnel.
- `data_dir` — default `./data`.
- `max_upload_mb` — default 2048.
- `admin_user` — default `admin`.
- `admin_password_hash` — bcrypt; saat pertama kali jalan, jika belum ada,
  server membuat password acak, menulis hash ke `config.json`, dan mencetaknya
  sekali ke konsol.
- `session_secret` — dibuat otomatis dan disimpan.

### Model Data (SQLite)

- `apps`: `id`, `slug` (unik, dipakai di URL), `name`, `description`,
  `api_key` (acak 32+ karakter), `public` (bool, default false), `active`
  (bool — sumber update aktif/nonaktif), `created_at`, `updated_at`.
- `releases`: `id`, `app_id`, `platform` (`windows|linux|android|web`),
  `version` (semver), `notes`, `filename`, `size`, `sha256`,
  `is_latest` (bool — hanya satu per app+platform), `created_at`.
- `settings`: pasangan key/value (mis. hash password admin bila tidak di
  config.json).

Aturan:
- Versi wajib format `major.minor.patch` (tiga angka non-negatif). Prerelease
  dan build metadata tidak didukung; input ditolak saat unggah.
- Rilis baru untuk app+platform otomatis menjadi `is_latest`, rilis lama tetap
  tersimpan dan bisa diunduh lewat URL versi spesifik; admin bisa mengubah
  rilis mana yang `is_latest`.
- File rilis disimpan di `data/files/<app-slug>/<platform>/<version>/<filename>`.
- Build web (zip) diekstrak ke `data/web/<app-slug>/` ; ekstraksi lama dihapus
  setelah ekstraksi baru berhasil (atomic swap via folder sementara).

### API Publik

Semua respons JSON. Autentikasi: header `X-API-Key: <api_key>` (atau query
`?key=` untuk klien yang sulit memasang header). Aplikasi dengan `public=true`
tidak butuh key. Aplikasi dengan `active=false` mengembalikan `404` / pesan
"update dinonaktifkan".

- `GET /api/v1/apps/{slug}/{platform}/latest?current={versi}`
  - Membalas `{ app, platform, current, latest, has_update, release: { version,
    notes, published_at, file: { name, size, sha256, download_url } } }`.
  - `has_update` dihitung server dari perbandingan semver `current` vs
    `latest`; jika `current` kosong, `has_update=true` bila ada rilis.
  - `web`: `file` berisi URL app web (`/web/{slug}/`) dan `version`.
- `GET /api/v1/apps/{slug}/{platform}/download/{version}` — mengunduh file
  rilis; mendukung `Range` (via `http.ServeContent`).
- `GET /web/{slug}/...` — menyajikan file statis build web. Untuk pengecekan
  versi web, panel menyediakan `GET /web/{slug}/version.json` berisi
  `{ version, published_at }` yang selalu diperbarui saat deploy.
- `GET /healthz` — status sederhana untuk tunnel/monitoring.

### Panel Admin

- `GET /admin/login` + `POST /admin/login` — login, cookie sesi HttpOnly,
  SameSite=Lax, ditandatangani HMAC; `POST /admin/logout`.
- `GET /admin` — daftar aplikasi: nama, slug, status aktif, jumlah rilis per
  platform, tombol tambah aplikasi.
- Form tambah/edit aplikasi: nama, slug (otomatis dari nama, bisa diubah),
  deskripsi, toggle `active`, toggle `public`, tombol salin/ganti API key.
- `GET /admin/apps/{slug}` — detail: kartu per platform menampilkan rilis
  latest; form unggah rilis (platform, versi, catatan rilis, file); daftar
  semua rilis dengan aksi jadikan latest, unduh, hapus.
- Unggah web berupa `.zip`; divalidasi zip tidak berisi path traversal
  (`..` / absolute).
- Semua form POST memakai CSRF token. Ukuran upload dibatasi `max_upload_mb`.
- UI server-rendered (`html/template` + CSS/JS kecil), di-embed, tanpa build
  step frontend.

### Alur Klien (ala VS Code)

1. Saat startup dan setiap interval (default 6 jam, bisa diatur aplikasi
   klien), panggil endpoint `latest` dengan versi terpasang.
2. Jika `has_update`: unduh file ke direktori sementara aplikasi, verifikasi
   SHA-256 dan ukuran. Gagal verifikasi → hapus, jangan tawarkan update.
3. Setelah file siap, aplikasi menampilkan tombol **"Restart untuk Update"**.
4. Saat diklik: aplikasi menutup diri, memasang versi baru, lalu membuka ulang.

Paket `pkg/updateclient` (Go) menyediakan:
- `New(Config{BaseURL, AppSlug, Platform, CurrentVersion, APIKey, Client})`
- `Check(ctx) (*UpdateInfo, error)`
- `Download(ctx, info, destPath) (*PreparedUpdate, error)` — unduh + verifikasi
  SHA-256, mendukung progres via callback opsional.
- `ApplyAndRestart(prepared, ...)` — helper Windows: menjalankan skrip batch
  sementara yang menunggu proses lama keluar, mengganti `.exe`, lalu
  menjalankan `.exe` baru; helper Linux: ganti binary lalu `exec`. Aplikasi
  cukup memanggil helper ini di handler tombol update.
- Panduan singkat + contoh untuk Android (Kotlin/HTTP: cek, unduh APK, buka
  installer via FileProvider/Intent) dan web (JS `fetch` ke `latest`,
  tampilkan banner, `location.reload()` setelah build baru di-deploy) ada di
  `docs/`.

### Aturan Detail & Kasus Tepi (keputusan builder)

- **Slug**: bebas diubah selama aplikasi belum punya rilis; setelah ada rilis,
  slug terkunci (field dinonaktifkan) agar URL klien dan folder file tidak
  rusak.
- **Web rollback**: file `.zip` rilis web tetap disimpan. Aksi "jadikan latest"
  untuk rilis web mengekstrak ulang zip rilis tersebut ke `data/web/{slug}/`
  dan menulis ulang `version.json`. Hapus rilis web yang sedang latest akan
  mengekstrak ulang rilis web tertinggi berikutnya, atau mengosongkan folder
  web bila tidak ada.
- **Trailing web & akses key**: `/web/{slug}/...` dan `version.json` selalu
  dapat diakses publik selama aplikasi `active=true` (browser tidak bisa
  mengirim `X-API-Key`). Endpoint `/api/v1/...` untuk platform `web` tetap
  mengikuti aturan `public`/API key aplikasi. Aplikasi web yang perlu privat
  dilindungi di Cloudflare Access.
- **`active=false`**: memblokir semua endpoint aplikasi (`latest`, `download`,
  `/web/{slug}/`, `version.json`, `/api/...`) dengan HTTP `404` dan body JSON
  error yang sama. Klien Go menganggap 404 sebagai error biasa (bukan update).
- **Hapus rilis**: boleh, termasuk yang `is_latest`. Jika yang dihapus adalah
  `is_latest`, rilis dengan versi tertinggi berikutnya untuk app+platform itu
  otomatis jadi `is_latest` (atau tidak ada latest bila habis). File rilis ikut
  dihapus.
- **Tanpa rilis**: `latest` membalas `200` dengan `has_update=false` dan
  `release=null`.
- **`current` tidak valid** (bukan format `major.minor.patch`): membalas `400`
  JSON error. `current` kosong/tidak dikirim: `has_update=true` bila ada rilis.
- **`has_update`** = `latest > current` memakai perbandingan numerik per
  komponen.

### Cloudflare Tunnel

- Jalankan server di `127.0.0.1:5454`.
- Di dashboard Cloudflare Zero Trust, arahkan public hostname (mis. 
  `update.domainmu.com`) ke `http://127.0.0.1:5454`. Tidak ada kode khusus
  di server; cukup pastikan `trusted proxy` tidak diperlukan untuk fitur ini.

## Yang Diserahkan ke Builder

- Tata letak HTML/CSS panel admin dan gaya visualnya.
- Skema detail dan migrasi SQLite (versi awal cukup satu migrasi).
- Format nomor versi yang diterima (semver ketat dengan validasi saat input).
- Batas ukuran/tipe file per platform (mis. Android wajib `.apk`, Windows
  `.exe`/`.zip`/`.msi`, Linux binary/`.tar.gz`/`.zip`, web `.zip`).
- Detail mekanisme restart di Windows (batch script vs helper exe) selama
  andal dan tidak meninggalkan file sementara.
- Daftar test otomatis (unit test handler/versi/auth, `httptest`).
