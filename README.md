# Update Server

Server update aplikasi self-hosted berbahasa Go untuk Windows, Linux, Android, dan web.
Berjalan lokal di port **5454**, punya panel admin web, dan bisa diekspos lewat Cloudflare Tunnel.

## Build & Jalankan

```bash
go build -o updateserver.exe ./cmd/updateserver
./updateserver.exe
```

Saat pertama kali jalan, server membuat `config.json` dan direktori `data/` di direktori kerja.
Password admin dibuat acak dan **dicetak sekali ke konsol**; catat password tersebut.
Untuk mereset password: kosongkan `"admin_password_hash"` di `config.json`, jalankan ulang server,
lalu catat password baru yang dicetak.

Panel admin: `http://127.0.0.1:5454/admin` (default user `admin`).

Opsi flag:

- `-config config.json` — lokasi file config
- `-listen 127.0.0.1:5454` — alamat listen (set `0.0.0.0:5454` bila klien LAN perlu akses langsung)
- `-data ./data` — direktori data

Isi `config.json`:

```json
{
  "listen_addr": "127.0.0.1:5454",
  "data_dir": "./data",
  "max_upload_mb": 2048,
  "admin_user": "admin",
  "admin_password_hash": "<bcrypt>",
  "session_secret": "<hex>",
  "session_hours": 24
}
```

Data tersimpan di `data/`:

- `data/update.db` — SQLite (aplikasi & rilis)
- `data/files/<slug>/<platform>/<version>/<file>` — file rilis
- `data/web/<slug>/` — build web yang sudah diekstrak + `version.json`

## Panel Admin

1. **Tambah aplikasi**: isi nama dan slug (slug otomatis dari nama, bisa diubah selama belum ada rilis).
2. **Detail aplikasi**:
   - atur nama, deskripsi, slug, toggle **Aktif** (sumber update on/off) dan **Publik** (tanpa API key);
   - lihat/salin/ganti API key;
   - unggah rilis per platform: `windows` (`.exe`/`.zip`/`.msi`), `linux` (binary tanpa ekstensi/`.tar.gz`/`.zip`),
     `android` (`.apk`), `web` (`.zip`; diekstrak otomatis ke `/web/<slug>/`);
   - versi wajib format `major.minor.patch` (mis. `1.2.3`);
   - rilis baru otomatis menjadi `latest`; aksi **Jadikan latest** untuk rollback, dan **Hapus**.
3. Aplikasi yang dinonaktifkan (`Aktif` mati) membalas `404` pada semua endpoint-nya.

## API Publik

Autentikasi: header `X-API-Key: <api_key>` (atau `?key=<api_key>` untuk klien yang sulit memasang header).
Aplikasi dengan `Publik` aktif tidak memerlukan key.

### Cek update

```
GET /api/v1/apps/{slug}/{platform}/latest?current=1.0.0
```

Respons:

```json
{
  "app": "hris",
  "platform": "windows",
  "current": "1.0.0",
  "latest": "1.2.0",
  "has_update": true,
  "release": {
    "version": "1.2.0",
    "notes": "catatan rilis",
    "published_at": "2026-12-18T07:00:00Z",
    "file": {
      "name": "hris.exe",
      "size": 12345678,
      "sha256": "…",
      "download_url": "/api/v1/apps/hris/windows/download/1.2.0"
    }
  }
}
```

- Tanpa `current`: `has_update=true` bila ada rilis.
- Tidak ada rilis: `200` dengan `has_update=false` dan `release=null`.
- Untuk platform `web`, `file.download_url` berisi `/web/{slug}/` dan `file.name` = `web`.

### Unduh file rilis

```
GET /api/v1/apps/{slug}/{platform}/download/{version}
```

Mendukung `Range`. Header `X-API-Key` diperlukan bila aplikasi tidak publik.

### Web

- `GET /web/{slug}/...` — file statis build web (publik selama aplikasi aktif)
- `GET /web/{slug}/version.json` — `{"version":"1.2.0","published_at":"…"}`

### Lain-lain

- `GET /healthz` → `{"status":"ok"}`

Kode error JSON (`{"error":"..."}`):

- `400` `invalid platform` / `invalid version` / `invalid file`
- `401` `unauthorized`
- `404` `not found` (aplikasi tidak ada / nonaktif / rilis tidak ada)
- `409` `version already exists`
- `413` `file too large`

## Klien Go (`pkg/updateclient`)

Alur ala VS Code: cek versi saat startup + berkala, unduh di latar belakang, lalu tampilkan tombol
"Restart untuk Update" saat file sudah terverifikasi.

```go
import (
	"context"
	"time"

	"updateserver/pkg/updateclient"
)

client := updateclient.New(updateclient.Config{
	BaseURL:        "http://127.0.0.1:5454", // atau domain tunnel, mis. https://update.domainmu.com
	AppSlug:        "hris",
	Platform:       "windows", // atau "linux"
	CurrentVersion: "1.0.0",
	APIKey:         "upd_xxx",
})

func checkAndPrepare() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, err := client.Check(ctx)
	if err != nil || !info.HasUpdate || info.Release == nil {
		return
	}
	// Unduh di goroutine agar UI tidak terblokir.
	go func() {
		dest := filepath.Join(os.TempDir(), info.Release.File.Name)
		prepared, err := client.Download(context.Background(), info, dest, nil)
		if err != nil {
			return
		}
		// Simpan prepared dan tampilkan tombol "Restart untuk Update" di UI.
		_ = prepared
	}()
}

// Di handler tombol "Restart untuk Update":
func onUpdateClicked(prepared *updateclient.PreparedUpdate, exePath string) {
	updateclient.ApplyAndRestart(updateclient.ApplyOptions{
		ExecutablePath: exePath,
		NewBinaryPath:  prepared.FilePath,
	})
}
```

Jalankan `checkAndPrepare` saat startup dan tiap beberapa jam (mis. `time.NewTicker(6 * time.Hour)`).
`ApplyAndRestart` mengganti binary/exe lalu membuka ulang aplikasi; di Windows ia menjalankan skrip
batch sementara yang menunggu proses lama keluar. Untuk rilis berformat `.zip`/installer, ekstrak/jalankan
sendiri sebelum memanggil helper.

## Cloudflare Tunnel

Server berjalan di `127.0.0.1:5454`. Di dashboard Cloudflare Zero Trust (Networks → Tunnels),
buat/ubah tunnel dan tambahkan public hostname, misalnya `update.domainmu.com` → `HTTP` → `http://127.0.0.1:5454`.
Jika memakai `config.yml` lokal:

```yaml
tunnel: <tunnel-id>
credentials-file: C:\Users\<user>\.cloudflared\<tunnel-id>.json
ingress:
  - hostname: update.domainmu.com
    service: http://127.0.0.1:5454
  - service: http_status:404
```

Jalankan `cloudflared tunnel run <nama-tunnel>`. HTTPS ditangani Cloudflare di sisi publik; server lokal
tetap HTTP. Untuk aplikasi web yang perlu privat, lindungi dengan Cloudflare Access.

Contoh klien Android dan web ada di `docs/client-android.md` dan `docs/client-web.md`.
