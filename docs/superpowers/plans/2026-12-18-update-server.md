# Server Update Aplikasi Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Membangun server update self-hosted berbahasa Go di port 5454 dengan panel admin web, API cek/unduh rilis multi-platform (Windows/Linux/Android/web), dan paket klien Go untuk alur update ala VS Code.

**Architecture:** Satu binary Go (`cmd/updateserver`) menyusun paket `internal/config`, `internal/semver`, `internal/store` (SQLite pure-Go), `internal/auth`, `internal/update` (logika file & deploy web), `internal/httpapi` (API publik + panel admin dengan template `html/template` yang di-embed), dan `pkg/updateclient` untuk aplikasi klien Go. Data tersimpan di `data/` (SQLite `update.db`, `files/`, `web/`).

**Tech Stack:** Go 1.27, stdlib `net/http` (routing pola Go 1.22+), `html/template`, `modernc.org/sqlite`, `golang.org/x/crypto/bcrypt`.

**Spec:** `D:\update-server\docs\superpowers\specs\2026-12-18-update-server-design.md`

## Global Constraints

- Module: `updateserver`. Binary: `updateserver.exe` dari `./cmd/updateserver`.
- Listen default `127.0.0.1:5454`; `data_dir` default `./data`; `max_upload_mb` default `2048`; `admin_user` default `admin`; TTL sesi default 24 jam.
- Platform valid: `windows`, `linux`, `android`, `web`.
- Versi ketat `^\d+\.\d+\.\d+$` — tanpa `v`, tanpa prerelease/build metadata, tepat tiga komponen.
- Ekstensi file rilis (case-insensitive): windows `.exe`/`.zip`/`.msi`; linux `.tar.gz`/`.zip` atau tanpa ekstensi; android `.apk`; web `.zip`.
- Path data: `data/files/<slug>/<platform>/<version>/<filename>`, build web di `data/web/<slug>/`, `data/web/<slug>/version.json` = `{"version":"x.y.z","published_at":"<RFC3339>"}`.
- Respons error API JSON selalu `{"error":"..."}` dengan kode yang ditentukan di task.
- Tidak ada dependensi frontend/build step; UI pakai `html/template` + CSS/JS statis yang di-embed.
- Jalankan `go test ./...` sebelum menyatakan tiap task selesai.

## Review Focus

- **Zip slip**: zip rilis web berisi entri `../`, path absolut, backslash, atau drive letter (`C:`) → unggah ditolak, build web lama tetap utuh. Test di Task 5.
- **Upload melebihi batas / terpotong**: body > `max_upload_mb` → ditolak `413`/`ErrTooLarge`, tidak ada record rilis dan file sementara tersisa. Test di Task 5 & 8.
- **Versi tidak valid**: upload `v1.2.3`, `1.2`, `1.2.3-beta` ditolak; `current` tidak valid di API → `400`. Test di Task 2, 5, 6.
- **Versi duplikat**: dua rilis app+platform+versi sama → `409`, rilis pertama dan status latest tidak berubah. Test di Task 3.
- **Unduhan rusak**: file dari server tidak cocok SHA-256/ukuran → klien menghapus file sementara dan mengembalikan error tanpa `PreparedUpdate`. Test di Task 10.

---

### Task 1: Scaffold proyek + paket config

**Files:**
- Create: `.gitignore`, `go.mod`, `internal/config/config.go`, `internal/config/config_test.go`

**Interfaces:**
- Consumes: tidak ada
- Produces: `config.Config{ListenAddr, DataDir, MaxUploadMB, AdminUser, AdminPasswordHash, SessionSecret, SessionHours}`; `config.Load(path string) (cfg *Config, generatedPassword string, err error)`; konstanta `DefaultListenAddr`, `DefaultDataDir`, `DefaultMaxUploadMB`, `DefaultAdminUser`, `DefaultSessionHours`.

- [ ] **Step 1: Inisialisasi repo & module**

```bash
cd /d/update-server
git init
```
Tulis `.gitignore` berisi: `/data/`, `/config.json`, `/updateserver.exe`, `/tmp/`.
Jalankan `go mod init updateserver`.

- [ ] **Step 2: Tulis test config yang gagal**

`internal/config/config_test.go` — test:
- `TestLoadCreatesDefaultsAndPassword`: file belum ada → `Load` mengembalikan default (`127.0.0.1:5454`, `./data`, 2048, `admin`, 24), `generatedPassword` tidak kosong, `AdminPasswordHash` bukan plaintext dan lolos `bcrypt.CompareHashAndPassword`, `SessionSecret` 64 hex char, file config tertulis.
- `TestLoadPreservesExisting`: panggilan kedua mengembalikan `generatedPassword == ""` dan hash/secret sama dengan panggilan pertama.
- `TestLoadRejectsInvalidJSON`: file berisi `{` → error.

Gunakan `bcrypt.CompareHashAndPassword` langsung di test.

- [ ] **Step 3: Jalankan test untuk memastikan gagal**

Run: `go test ./internal/config/ -v`
Expected: FAIL (package/belum ada).

- [ ] **Step 4: Implementasi `internal/config/config.go`**

```go
package config

const (
    DefaultListenAddr   = "127.0.0.1:5454"
    DefaultDataDir      = "./data"
    DefaultMaxUploadMB  = 2048
    DefaultAdminUser    = "admin"
    DefaultSessionHours = 24
)

type Config struct {
    ListenAddr        string `json:"listen_addr"`
    DataDir           string `json:"data_dir"`
    MaxUploadMB       int    `json:"max_upload_mb"`
    AdminUser         string `json:"admin_user"`
    AdminPasswordHash string `json:"admin_password_hash"`
    SessionSecret     string `json:"session_secret"`
    SessionHours      int    `json:"session_hours"`
}

func Load(path string) (cfg *Config, generatedPassword string, err error)
```
Perilaku: mulai dari default; jika file ada, unmarshal JSON ke atas default (field kosong tetap default jika nil; jika `max_upload_mb`/`session_hours` <= 0 pakai default). Jika `AdminPasswordHash == ""` → buat password acak 16 karakter alfanumerik, hash dengan `golang.org/x/crypto/bcrypt` (cost default), isi `generatedPassword`. Jika `SessionSecret == ""` → 32 byte acak hex. Tulis file `0600` (MkdirAll parent) setiap kali file belum ada atau diubah.

- [ ] **Step 5: Jalankan test**

Run: `go test ./internal/config/ -v`
Expected: PASS. Lalu `go mod tidy`.

- [ ] **Step 6: Commit**

```bash
git add .gitignore go.mod go.sum internal/config
git commit -m "add project scaffold and config loader"
```

---

### Task 2: Parsing & perbandingan versi

**Files:**
- Create: `internal/semver/semver.go`, `internal/semver/semver_test.go`

**Interfaces:**
- Consumes: tidak ada
- Produces: `semver.Version{Major, Minor, Patch int}`; `semver.Parse(s string) (Version, error)`; `semver.Compare(a, b Version) int`; `(Version).String() string`.

- [ ] **Step 1: Tulis test yang gagal**

`internal/semver/semver_test.go`:
- `TestParseValid`: `"1.2.3"` → `{1,2,3}`; `"0.0.0"`; `"10.20.30"`.
- `TestParseInvalid`: tolak `""`, `"1"`, `"1.2"`, `"v1.2.3"`, `"1.2.3-beta"`, `"1.2.3+build"`, `"1.2.x"`, `"-1.0.0"`, `" 1.2.3"`, `"1..2"`.
- `TestCompare`: `1.10.0 > 1.9.3`, `2.0.0 > 1.99.99`, `1.2.3 == 1.2.3`, `1.2.4 > 1.2.3`.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/semver/ -v`

- [ ] **Step 3: Implementasi `semver.go`**

`Parse` memvalidasi regex `^\d+\.\d+\.\d+$` (tanpa spasi/leading zero sign), parse tiga `strconv.Atoi`, tolak overflow. `Compare` membandingkan Major, lalu Minor, lalu Patch; kembali `-1/0/1`.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/semver/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/semver
git commit -m "add strict semver parsing and comparison"
```

---

### Task 3: Store SQLite (apps & releases)

**Files:**
- Create: `internal/store/store.go`, `internal/store/store_test.go`

**Interfaces:**
- Consumes: `semver.Parse`, `semver.Compare`
- Produces:
```go
package store

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("conflict")

type App struct {
    ID int64
    Slug, Name, Description string
    APIKey string
    Public, Active bool
    CreatedAt, UpdatedAt time.Time
}
type Release struct {
    ID, AppID int64
    Platform, Version, Notes, Filename string
    Size int64
    SHA256 string
    IsLatest bool
    CreatedAt time.Time
}
type Store struct{ /* db *sql.DB */ }

func Open(path string) (*Store, error)
func (s *Store) Close() error
func (s *Store) CreateApp(a *App) error
func (s *Store) GetAppBySlug(slug string) (*App, error)
func (s *Store) GetAppByID(id int64) (*App, error)
func (s *Store) ListApps() ([]App, error)
func (s *Store) UpdateApp(a *App) error
func (s *Store) HasReleases(appID int64) (bool, error)
func (s *Store) CreateRelease(r *Release) error
func (s *Store) GetLatestRelease(appID int64, platform string) (*Release, error)
func (s *Store) GetRelease(appID int64, platform, version string) (*Release, error)
func (s *Store) GetReleaseByID(id int64) (*Release, error)
func (s *Store) ListReleases(appID int64) ([]Release, error)
func (s *Store) SetLatestRelease(appID, releaseID int64) error
func (s *Store) DeleteRelease(releaseID int64) (*Release, error)
```

- [ ] **Step 1: Tulis test yang gagal**

`internal/store/store_test.go` memakai `t.TempDir()`, `Open(filepath.Join(dir, "test.db"))`:
- `TestAppCRUD`: CreateApp → GetAppBySlug/GetAppByID sama; slug duplikat → `ErrConflict`; UpdateApp mengubah name/desc/public/active/api_key/slug; GetAppBySlug yang hilang → `ErrNotFound`; ListApps mengembalikan semua terurut `name`.
- `TestCreateReleaseSetsLatest`: unggah 1.0.0 lalu 2.0.0 → `GetLatestRelease` = 2.0.0, 1.0.0 `IsLatest=false`; versi duplikat app+platform → `ErrConflict`; versi sama di platform lain boleh.
- `TestSetLatestRelease`: SetLatest ke 1.0.0 → latest = 1.0.0, 2.0.0 bukan; release ID milik app lain → `ErrNotFound`.
- `TestDeleteReleasePromotesNext`: rilis 1.0.0, 1.9.0, 1.10.0; hapus 1.10.0 → latest = 1.9.0 (perbandingan numerik semver, bukan string); hapus 1.9.0 → latest = 1.0.0; hapus 1.0.0 → `GetLatestRelease` = `ErrNotFound`.
- `TestHasReleases`: false sebelum ada rilis, true sesudahnya.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/store/ -v`
Expected: FAIL.

- [ ] **Step 3: Implementasi `store.go`**

`Open`: `sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")`, `db.SetMaxOpenConns(1)`, jalankan skema dari spesifikasi (tabel `apps` dan `releases`, kolom persis seperti bagian Model Data; `releases` punya `UNIQUE(app_id, platform, version)`). Mapping bool ↔ INTEGER. Deteksi pelanggaran unique → `ErrConflict` (cek error string SQLite "UNIQUE constraint failed"). `CreateRelease` dalam transaksi: `UPDATE releases SET is_latest=0 WHERE app_id=? AND platform=?`, lalu insert dengan `is_latest=1`. `SetLatestRelease` dalam transaksi: pastikan release ada dan `app_id` cocok (jika tidak `ErrNotFound`), unset semua platform itu, set `is_latest=1`. `DeleteRelease` dalam transaksi: ambil release, hapus; jika `is_latest`, ambil semua rilis tersisa app+platform itu, pilih tertinggi via `semver.Compare`, set `is_latest=1`. Waktu simpan `time.Now().UTC()` format RFC3339Nano.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/store/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/store go.mod go.sum
git commit -m "add sqlite store for apps and releases"
```

---

### Task 4: Auth (password, sesi, CSRF, API key)

**Files:**
- Create: `internal/auth/auth.go`, `internal/auth/auth_test.go`

**Interfaces:**
- Consumes: tidak ada
- Produces:
```go
package auth

const SessionCookieName = "updateserver_session"

func HashPassword(password string) (string, error)
func CheckPassword(hash, password string) bool
func GenerateAPIKey() (string, error) // "upd_" + 48 hex chars

type Sessions struct{ /* secret []byte; ttl time.Duration */ }
func NewSessions(secret []byte, ttl time.Duration) *Sessions
func (s *Sessions) New(user string) string
func (s *Sessions) Verify(token string) (user string, ok bool)
func (s *Sessions) CSRF(token string) string
```

- [ ] **Step 1: Tulis test yang gagal**

`internal/auth/auth_test.go`:
- Password: hash ≠ plaintext, `CheckPassword` true untuk benar, false untuk salah.
- `TestSessionRoundTrip`: `New("admin")` → `Verify` mengembalikan `"admin", true`; token diubah satu karakter → `false`; token kedaluwarsa (ttl negatif / secret beda) → `false`.
- `TestCSRFStableAndBound`: `CSRF(tokenA)` deterministik, beda untuk tokenB, dan bukan token itu sendiri.
- `TestGenerateAPIKey`: prefix `upd_`, panjang 52, dua panggilan berbeda.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/auth/ -v`

- [ ] **Step 3: Implementasi `auth.go`**

`HashPassword`/`CheckPassword` pakai `bcrypt.GenerateFromPassword` (cost default) / `CompareHashAndPassword`. Token sesi: payload `user + "|" + strconv.FormatInt(exp.Unix(), 10)` di-encode base64 RawURL; tanda tangan `hex(HMAC-SHA256(secret, payload))`; format `payload.sig`; `Verify` cek HMAC constant-time (`hmac.Equal`), expiry > now, lalu kembalikan user. `CSRF(token)`: `hex(HMAC-SHA256(secret, "csrf:"+token))[:32]`. `GenerateAPIKey`: `crypto/rand` 24 byte → hex, prefix `upd_`.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/auth/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/auth
git commit -m "add admin auth, sessions, csrf and api key helpers"
```

---

### Task 5: Layanan update (cek versi, simpan rilis, deploy web)

**Files:**
- Create: `internal/update/service.go`, `internal/update/web.go`, `internal/update/service_test.go`

**Interfaces:**
- Consumes: `store.*`, `semver.*`
- Produces:
```go
package update

var (
    ErrBadPlatform = errors.New("invalid platform")
    ErrBadVersion  = errors.New("invalid version")
    ErrBadFile     = errors.New("invalid file")
    ErrTooLarge    = errors.New("file too large")
)

type FileInfo struct {
    Name        string `json:"name"`
    Size        int64  `json:"size"`
    SHA256      string `json:"sha256"`
    DownloadURL string `json:"download_url"`
}
type ReleaseInfo struct {
    Version     string    `json:"version"`
    Notes       string    `json:"notes"`
    PublishedAt time.Time `json:"published_at"`
    File        FileInfo  `json:"file"`
}
type CheckResult struct {
    App       string       `json:"app"`
    Platform  string       `json:"platform"`
    Current   string       `json:"current"`
    Latest    string       `json:"latest"`
    HasUpdate bool         `json:"has_update"`
    Release   *ReleaseInfo `json:"release"`
}

type Service struct {
    Store          *store.Store
    DataDir        string
    MaxUploadBytes int64
}

func (s *Service) Latest(app *store.App, platform, current string) (*CheckResult, error)
func (s *Service) SaveRelease(app *store.App, platform, version, notes, filename string, r io.Reader) (*store.Release, error)
func (s *Service) SetLatest(app *store.App, releaseID int64) error
func (s *Service) DeleteRelease(app *store.App, releaseID int64) error
func (s *Service) FilePath(appSlug string, r *store.Release) string
func (s *Service) WebDir(slug string) string
```

- [ ] **Step 1: Tulis test yang gagal**

`internal/update/service_test.go` (helper `newTestService(t)` membuat store + `DataDir: t.TempDir()`, `MaxUploadBytes: 1<<20`; helper membuat app):
- `TestLatestNoRelease`: `HasUpdate=false`, `Release=nil`, `Latest=""`.
- `TestLatestCompare`: rilis 1.10.0; current `"1.9.0"` → `HasUpdate=true`, `Release.Version="1.10.0"`, `File.DownloadURL="/api/v1/apps/<slug>/windows/download/1.10.0"`; current `"1.10.0"` → `HasUpdate=false` tapi `Release` tetap terisi; current `""` → `HasUpdate=true`; current `"v1.10.0"` → `ErrBadVersion`; platform `"ios"` → `ErrBadPlatform`.
- `TestLatestWeb`: rilis web → `File.DownloadURL="/web/<slug>/"`, `File.Name="web"`.
- `TestSaveRelease`: file `.exe` untuk windows tersimpan di `data/files/<slug>/windows/1.2.3/app.exe`, ukuran & SHA-256 cocok dengan isi, record `IsLatest=true`; ekstensi salah (`windows` + `.apk`) → `ErrBadFile`; versi salah (`1.2`) → `ErrBadVersion`; platform salah → `ErrBadPlatform`; ukuran > `MaxUploadBytes` → `ErrTooLarge` dan tidak ada file tersisa di `data/files` maupun `data/tmp`.
- `TestSaveReleaseLinuxExtensions`: `.tar.gz`, `.zip`, dan nama tanpa ekstensi (`hris`) diterima; `.exe` ditolak.
- `TestWebDeployAndRollback`: unggah zip web v1.0.0 (berisi `index.html` isi "v1") lalu v2.0.0 (isi "v2") → `data/web/<slug>/index.html` berisi "v2" dan `version.json` version `2.0.0`; `SetLatest` ke rilis 1.0.0 → file kembali "v1" dan `version.json` `1.0.0`; `DeleteRelease` rilis 1.0.0 yang sedang latest → kembali ke `2.0.0`; hapus 2.0.0 → direktori web kosong/terhapus.
- `TestWebZipSlipRejected`: zip berisi `../evil.txt`, `/abs.txt`, `a\\b.txt` masing-masing → `SaveRelease` mengembalikan `ErrBadFile`, tidak ada file di luar `data/web/<slug>`, build web lama tidak berubah, dan tidak ada record rilis tersimpan.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/update/ -v`

- [ ] **Step 3: Implementasi `service.go` & `web.go`**

`service.go`:
- `Latest`: validasi platform; jika `current != ""` parse semver (`ErrBadVersion`); ambil `GetLatestRelease` (`ErrNotFound` → tanpa rilis); hitung `HasUpdate = current == "" || Compare(latest, current) > 0`; bangun `CheckResult` dan `FileInfo` (web: `Name="web"`, `DownloadURL="/web/<slug>/"`; lainnya: `DownloadURL="/api/v1/apps/<slug>/<platform>/download/<version>"`).
- `SaveRelease`: validasi platform, semver, ekstensi sesuai Global Constraints (`ErrBadFile`); `filename = filepath.Base(filename)`; tulis ke `data/tmp/<rand>` sambil menghitung size + sha256 via `io.MultiWriter` dengan `io.LimitReader` `MaxUploadBytes+1` (jika > batas → hapus temp, `ErrTooLarge`); pindahkan ke `data/files/<slug>/<platform>/<version>/<filename>`; `Store.CreateRelease` (error → hapus file, teruskan error); jika platform `web`, panggil `extractWeb` (gagal → hapus record & file, kembalikan error). `CreatedAt = time.Now().UTC()`.
- `SetLatest`: `Store.SetLatestRelease(app.ID, releaseID)`; ambil release via `GetReleaseByID`; jika platform `web` panggil `extractWeb` dari zip tersimpan.
- `DeleteRelease`: ambil release & pastikan `release.AppID == app.ID` (jika tidak `ErrNotFound`); `Store.DeleteRelease`; hapus file rilis; jika platform `web`: ambil latest web baru — ada → `extractWeb` dari zip-nya; tidak ada → `os.RemoveAll(WebDir(slug))`.

`web.go`:
- `extractWeb(appSlug, zipPath, version string, publishedAt time.Time) error`: buka zip; buat `data/web/.extract-<rand>`; untuk tiap entri: tolak jika nama mengandung `\` atau `:` atau diawali `/`, atau `path.Clean(name)` diawali `..`; tulis file/direktori; tulis `version.json` (`{"version":...,"published_at":...}`); swap: rename `data/web/<slug>` lama ke `.old` (jika ada), rename temp ke target, hapus `.old`; error → hapus temp dan biarkan lama utuh. Semua kegagalan validasi → `ErrBadFile`.
- `FileInfo` untuk web di `Latest`, `FilePath(appSlug, r)` = `filepath.Join(DataDir, "files", appSlug, r.Platform, r.Version, r.Filename)`, `WebDir(slug)` = `filepath.Join(DataDir, "web", slug)`.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/update/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/update
git commit -m "add update service with release storage and web deploy"
```

---

### Task 6: API publik HTTP

**Files:**
- Create: `internal/httpapi/server.go`, `internal/httpapi/public.go`, `internal/httpapi/public_test.go`

**Interfaces:**
- Consumes: `store.*`, `update.*`, `auth.*`, `config.*`
- Produces:
```go
package httpapi

type Server struct {
    Store    *store.Store
    Service  *update.Service
    Config   *config.Config
    Sessions *auth.Sessions
    // field internal: templates *template.Template, mux *http.ServeMux
}
func New(store *store.Store, svc *update.Service, cfg *config.Config, sessions *auth.Sessions) (*Server, error)
func (s *Server) Handler() http.Handler
```
Rute publik: `GET /healthz`, `GET /api/v1/apps/{slug}/{platform}/latest`, `GET /api/v1/apps/{slug}/{platform}/download/{version}`, `GET /web/{slug}/{path...}`.

- [ ] **Step 1: Tulis test yang gagal**

`internal/httpapi/public_test.go` (helper `newTestServer(t)` membuat store/service/config/sessions di temp dir, mengembalikan `*Server`, `*store.App`, dan helper request):
- `TestHealthz`: 200, body JSON `status` = `ok`.
- `TestLatestAuth`: tanpa key → 401; key salah → 401; `X-API-Key` benar → 200; `?key=` benar → 200; app `Public=true` tanpa key → 200.
- `TestLatestInactive`: app `Active=false` dengan key benar → 404 `{"error":"not found"}`.
- `TestLatestContract`: rilis windows 1.2.0; `?current=1.0.0` → `has_update=true`, `latest="1.2.0"`, `release.file.sha256` cocok; `?current=1.2.0` → `has_update=false`; `?current=bad` → 400 `{"error":"invalid version"}`; app tidak ada → 404; platform `ios` → 400 `{"error":"invalid platform"}`; tanpa `current` → `has_update=true`.
- `TestDownload`: versi benar → 200, header `Content-Disposition` memuat nama file, body = isi file; `Range: bytes=0-3` → 206; versi tidak ada → 404; tanpa key → 401.
- `TestWebServing`: app web aktif dengan `index.html` → `GET /web/<slug>/` 200 berisi html; `GET /web/<slug>/version.json` 200 JSON version; app nonaktif → 404; `..` di path tidak keluar dari folder (404).

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 3: Implementasi `server.go` & `public.go`**

`server.go`: `New` mem-parse template dari `web.FS` (`templates/*.html`; pada task ini boleh belum ada template → buat `web/embed.go` + folder `web/templates` kosong berisi placeholder `base.html` agar `New` berhasil, lengkapnya diisi Task 7); daftarkan semua rute memakai `http.NewServeMux` pola `GET /...`. Helper:
- `writeJSON(w, status int, v any)`
- `writeError(w, status int, msg string)` → `{"error": msg}`
- `authorizeApp(r *http.Request, app *store.App) bool`: `app.Public` true → true; key = `r.Header.Get("X-API-Key")` atau `r.URL.Query().Get("key")`; `subtle.ConstantTimeCompare` dengan `app.APIKey`.
- `loadActiveApp(w, r) (*store.App, bool)`: ambil `{slug}`, `GetAppBySlug`; `ErrNotFound` atau `!Active` → `writeError(404, "not found")`, return false.

`public.go`:
- `handleHealthz`: `200 {"status":"ok"}`.
- `handleLatest`: loadActiveApp; `!authorizeApp` → 401 `"unauthorized"`; validasi platform milik `update` (error `ErrBadPlatform` → 400 `"invalid platform"`); panggil `Service.Latest(app, platform, r.URL.Query().Get("current"))`; `ErrBadVersion` → 400 `"invalid version"`; error lain → 500; 200 JSON.
- `handleDownload`: loadActiveApp; authorize; `{version}` → `Store.GetRelease(app.ID, platform, version)`; 404 jika tidak ada; buka file `Service.FilePath(app.Slug, rel)`; jika `IsNotExist` → 404; set `Content-Disposition: attachment; filename="<filename>"` dan `Content-Type: application/octet-stream`; `http.ServeContent(w, r, rel.Filename, rel.CreatedAt, f)`.
- `handleWeb`: ambil `{slug}`, `{path...}`; app harus ada & aktif (jika tidak `http.NotFound`); `rel := path.Clean("/" + r.PathValue("path"))`; jika berakhir `/` atau rel == `/` tambahkan `index.html`; file path = `filepath.Join(Service.WebDir(slug), filepath.FromSlash(rel))`; pastikan tidak keluar dari WebDir (cek prefix path); `http.ServeFile`.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/httpapi web
git commit -m "add public update api and static web serving"
```

---

### Task 7: Panel admin — login, sesi, manajemen aplikasi

**Files:**
- Create: `web/embed.go`, `web/static/style.css`, `web/templates/base.html`, `web/templates/login.html`, `web/templates/apps.html`, `web/templates/app_new.html`, `web/templates/app_detail.html`
- Create: `internal/httpapi/admin.go`, `internal/httpapi/admin_test.go`

**Interfaces:**
- Consumes: Task 4 `auth.Sessions`, Task 6 `Server` & helper `writeError`.
- Produces: `web.FS` (`//go:embed templates/*.html static/*`); middleware `requireAdmin(next http.HandlerFunc) http.HandlerFunc`; helper `checkCSRF(r *http.Request) bool` (bandingkan form `_csrf` dengan `Sessions.CSRF(token cookie)` constant-time); rute admin:
  - `GET /admin/login`, `POST /admin/login`, `POST /admin/logout`
  - `GET /admin/`, `GET /admin/apps/new`, `POST /admin/apps`
  - `GET /admin/apps/{slug}`, `POST /admin/apps/{slug}/edit`, `POST /admin/apps/{slug}/rotate-key`

- [ ] **Step 1: Tulis test yang gagal**

`internal/httpapi/admin_test.go` (config test: `AdminPasswordHash` dari `auth.HashPassword("secret")`, `AdminUser: "admin"`):
- `TestAdminRequiresLogin`: `GET /admin/` tanpa cookie → 303 ke `/admin/login`.
- `TestAdminLoginLogout`: `POST /admin/login` form user/password salah → 401; benar → 303 `/admin` + cookie `updateserver_session`; `GET /admin/` dengan cookie → 200; `POST /admin/logout` tanpa `_csrf` → 403; dengan `_csrf` benar → cookie dihapus & 303 login.
- `TestCreateApp`: POST `/admin/apps` (dengan `_csrf`, `name=HRIS Desktop`, `slug=` kosong) → 303 `/admin/apps/hris-desktop`; app tersimpan dengan `APIKey` prefix `upd_`, `Active=true`, `Public=false`; slug duplikat → 400 dan tidak menambah app; slug tidak valid (`"A B"`) → 400.
- `TestEditApp`:
  - ubah name/description/public/active → tersimpan.
  - ubah slug saat belum ada rilis → berhasil (slug baru dipakai).
  - ubah slug saat sudah ada rilis → 400, slug tetap; nama/deskripsi tetap bisa diubah.
  - `rotate-key` → APIKey berubah.
- `TestAdminPostRejectsBadCSRF`: POST `/admin/apps` dengan `_csrf` salah → 403, tidak ada app dibuat.
- `TestDetailShowsAPIKeyAndUrls`: halaman detail memuat API key app, URL cek `/api/v1/apps/<slug>/windows/latest`, dan form unggah.

Templat harus memuat: form login (`user`, `password`), daftar app (nama, slug, badge aktif, link detail), form app baru (`name`, `slug`, `description`), halaman detail (edit form: `name`, `slug`, `description`, checkbox `active`, `public`; tombol `_csrf`; API key + tombol salin; URL cek; form upload `platform`, `version`, `notes`, `file`; daftar rilis dengan aksi `latest` & `delete` — aksi rilis diuji di Task 8).

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 3: Implementasi template & static**

- `web/embed.go`: `package web` + `//go:embed templates/*.html static/*` `var FS embed.FS`.
- `web/templates/base.html`: define `"header"` (judul + link Admin/Logout dengan form POST `_csrf`) dan `"footer"`.
- `login.html`, `apps.html`, `app_new.html`, `app_detail.html` memakai `{{template "header" .}} ... {{template "footer" .}}`. Tampilan diserahkan ke builder; `style.css` minimal rapi dan responsif.
- Data template detail: `App`, `Releases []store.Release`, `Latest map[string]*store.Release`, `CSRF`, `APIKey`, `Msg`, `Err`. Data list: `Apps []store.App`, `CSRF`, `Msg`.

- [ ] **Step 4: Implementasi `admin.go`**

- Cookie: `Name: auth.SessionCookieName`, `Path: "/"`, `HttpOnly: true`, `SameSite: http.SameSiteLaxMode`, `MaxAge` = SessionHours*3600, `Secure` = `r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"`.
- `handleLoginGet`: render login.html. `handleLoginPost`: cek `user == cfg.AdminUser` dan `auth.CheckPassword(cfg.AdminPasswordHash, password)`; gagal → 401 render login dengan error; sukses → set cookie `Sessions.New(user)`, 303 `/admin`.
- `requireAdmin`: baca cookie; `Sessions.Verify` gagal → 303 `/admin/login`; simpan token mentah di context atau parameter handler.
- `checkCSRF`: ambil cookie token + `r.FormValue("_csrf")`; `subtle.ConstantTimeCompare` dengan `Sessions.CSRF(token)`.
- Semua POST admin memanggil `checkCSRF` lebih dulu (gagal → 403); parsing form memakai `r.ParseForm()`.
- `handleAppsList`: `ListApps`, render `apps.html`.
- `handleCreateApp`: slug kosong → slugify nama (lowercase, non-alfanumerik → `-`, trim `-`); validasi regex `^[a-z0-9][a-z0-9-]{0,48}$` (gagal → 400 render form); `auth.GenerateAPIKey()`; `Active=true`; `CreateApp`; `ErrConflict` → 400; sukses 303 detail.
- `handleAppDetail`: load app (tidak ada → 404); `ListReleases`; buat `Latest` map per platform dari release `IsLatest`; render.
- `handleEditApp`: form name, slug, description, active, public. Jika slug berubah: `HasReleases` true → 400 render detail dengan error "slug terkunci"; false → validasi & pakai slug baru. Update via `Store.UpdateApp`; 303 detail.
- `handleRotateKey`: generate key baru, `UpdateApp`, 303 detail.

- [ ] **Step 5: Jalankan test (PASS)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 6: Commit**

```bash
git add internal/httpapi web
git commit -m "add admin login and app management panel"
```

---

### Task 8: Panel admin — unggah & kelola rilis

**Files:**
- Modify: `internal/httpapi/admin.go` (rute & handler rilis)
- Modify: `internal/httpapi/admin_test.go`
- Modify: `web/templates/app_detail.html` (form unggah + aksi rilis)

**Interfaces:**
- Consumes: `update.Service.SaveRelease`, `SetLatest`, `DeleteRelease`; helper admin Task 7.
- Produces: rute `POST /admin/apps/{slug}/releases`, `POST /admin/apps/{slug}/releases/{id}/latest`, `POST /admin/apps/{slug}/releases/{id}/delete`.

- [ ] **Step 1: Tulis test yang gagal**

Tambahan di `admin_test.go` (login dulu, ambil `_csrf` dari halaman detail atau hitung `Sessions.CSRF(token)`):
- `TestUploadRelease`: multipart form `platform=windows`, `version=1.0.0`, `notes=rilis awal`, `file=@app.exe` → 303 detail; release tersimpan dengan sha256/size benar; halaman detail memuat `1.0.0` dan URL unduh; file ada di `data/files/<slug>/windows/1.0.0/app.exe`.
- `TestUploadRejectsBadVersionAndFile`: `version=1.0-beta` → 400 & tak ada record; `windows` + `.apk` → 400; `web` + file bukan zip → 400; body melebihi `max_upload_mb` (set `MaxUploadBytes` kecil di test, mis. 1024) → 413 `{"error":"file too large"}` dan tidak ada record/file sementara.
- `TestUploadWebZip`: multipart `platform=web`, `version=1.0.0`, file zip berisi `index.html` → 303; `data/web/<slug>/index.html` ada; `GET /web/<slug>/version.json` memuat `1.0.0`.
- `TestSetLatestRelease`: dua rilis windows 1.0.0 & 2.0.0 → POST latest ke id 1.0.0 → 303; `GET latest` API mengembalikan 1.0.0.
- `TestDeleteRelease`: hapus rilis latest → 303; release hilang dari store, file terhapus, API latest menunjuk rilis tersisa atau `has_update=false`.
- `TestReleaseActionsWrongApp`: POST latest/delete untuk release id milik app lain → 404.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 3: Implementasi handler rilis di `admin.go`**

- `handleUploadRelease`: `checkCSRF` (catatan: untuk multipart, `r.ParseMultipartForm` dulu baru `r.FormValue("_csrf")`; batasi body dengan `http.MaxBytesReader(w, r.Body, svc.MaxUploadBytes + 2<<20)`). Jika `*http.MaxBytesError` atau ukuran file > `MaxUploadBytes` → 413 `{"error":"file too large"}` (jika klien menerima JSON; test menerima status 413). Ambil `platform`, `version`, `notes`, file (`r.FormFile("file")` + `fileHeader.Filename`). Panggil `svc.SaveRelease(app, platform, version, notes, filename, f)`. Map error: `ErrBadPlatform` → 400 `"invalid platform"`, `ErrBadVersion` → 400 `"invalid version"`, `ErrBadFile` → 400 `"invalid file"`, `ErrTooLarge` → 413 `"file too large"`, `store.ErrConflict` → 409 `"version already exists"`. Sukses → 303 detail.
- `handleSetLatest`: `checkCSRF`; parse `{id}`; `svc.SetLatest(app, id)`; error `ErrNotFound`/`store.ErrNotFound` → 404; sukses 303.
- `handleDeleteRelease`: `checkCSRF`; parse `{id}`; `svc.DeleteRelease(app, id)`; `store.ErrNotFound` → 404; sukses 303.
- Daftarkan rute di `Server.Handler()`. Form HTML di `app_detail.html` menyertakan `_csrf` di tiap form.

- [ ] **Step 4: Jalankan test (PASS)**

Run: `go test ./internal/httpapi/ -v`

- [ ] **Step 5: Commit**

```bash
git add internal/httpapi web
git commit -m "add admin release upload, set latest and delete actions"
```

---

### Task 9: Wiring `cmd/updateserver` + smoke test

**Files:**
- Modify: `cmd/updateserver/main.go`

**Interfaces:**
- Consumes: semua paket sebelumnya.
- Produces: binary `updateserver.exe` dengan flag `-config` (default `config.json`), `-listen`, `-data`.

- [ ] **Step 1: Implementasi `main.go`**

```go
func main() {
    cfgPath := flag.String("config", "config.json", "path to config file")
    listen := flag.String("listen", "", "override listen_addr")
    dataDir := flag.String("data", "", "override data_dir")
    flag.Parse()

    cfg, genPw, err := config.Load(*cfgPath)
    if err != nil { log.Fatal(err) }
    if *listen != "" { cfg.ListenAddr = *listen }
    if *dataDir != "" { cfg.DataDir = *dataDir }

    if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil { log.Fatal(err) }
    st, err := store.Open(filepath.Join(cfg.DataDir, "update.db"))
    if err != nil { log.Fatal(err) }
    defer st.Close()

    svc := &update.Service{Store: st, DataDir: cfg.DataDir, MaxUploadBytes: int64(cfg.MaxUploadMB) << 20}
    sessions := auth.NewSessions([]byte(cfg.SessionSecret), time.Duration(cfg.SessionHours)*time.Hour)
    srv, err := httpapi.New(st, svc, cfg, sessions)
    if err != nil { log.Fatal(err) }

    log.Printf("update server listening on http://%s", cfg.ListenAddr)
    log.Printf("admin panel: http://%s/admin  (user: %s)", cfg.ListenAddr, cfg.AdminUser)
    if genPw != "" {
        log.Printf("GENERATED ADMIN PASSWORD (catat sekarang): %s", genPw)
    }
    if err := http.ListenAndServe(cfg.ListenAddr, srv.Handler()); err != nil { log.Fatal(err) }
}
```

- [ ] **Step 2: Build**

Run: `go build -o updateserver.exe ./cmd/updateserver`
Expected: sukses tanpa error.

- [ ] **Step 3: Smoke test runtime di port 5454**

Jalankan di background: `./updateserver.exe` (dari `D:\update-server`, config & data dibuat otomatis). Lalu:
- `curl -s http://127.0.0.1:5454/healthz` → `{"status":"ok"}`
- `curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:5454/admin/` → `303`
- `curl -s http://127.0.0.1:5454/admin/login` → `200`
- `curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:5454/api/v1/apps/x/windows/latest` → `404`

Matikan server setelah smoke test. Pastikan `git status` bersih dari `data/` dan `config.json` (sudah di `.gitignore`).

- [ ] **Step 4: Jalankan semua test**

Run: `go test ./...`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add cmd/updateserver/main.go
git commit -m "wire updateserver main entrypoint"
```

---

### Task 10: Paket klien Go `pkg/updateclient`

**Files:**
- Create: `pkg/updateclient/client.go`, `pkg/updateclient/apply.go`, `pkg/updateclient/apply_windows.go`, `pkg/updateclient/apply_unix.go`, `pkg/updateclient/client_test.go`

**Interfaces:**
- Consumes: tidak ada (JSON disalin lokal agar SDK mandiri)
- Produces:
```go
package updateclient

type Config struct {
    BaseURL        string
    AppSlug        string
    Platform       string
    CurrentVersion string
    APIKey         string
    HTTPClient     *http.Client // opsional
}
type Client struct{ /* ... */ }
func New(cfg Config) *Client

type FileInfo struct {
    Name        string `json:"name"`
    Size        int64  `json:"size"`
    SHA256      string `json:"sha256"`
    DownloadURL string `json:"download_url"`
}
type ReleaseInfo struct {
    Version     string    `json:"version"`
    Notes       string    `json:"notes"`
    PublishedAt time.Time `json:"published_at"`
    File        FileInfo  `json:"file"`
}
type UpdateInfo struct {
    App       string       `json:"app"`
    Platform  string       `json:"platform"`
    Current   string       `json:"current"`
    Latest    string       `json:"latest"`
    HasUpdate bool         `json:"has_update"`
    Release   *ReleaseInfo `json:"release"`
}
type PreparedUpdate struct {
    Version  string
    FilePath string
    Release  *ReleaseInfo
}

func (c *Client) Check(ctx context.Context) (*UpdateInfo, error)
func (c *Client) Download(ctx context.Context, info *UpdateInfo, destPath string, progress func(done, total int64)) (*PreparedUpdate, error)

type ApplyOptions struct {
    ExecutablePath string   // path exe/binary yang sedang berjalan
    NewBinaryPath  string   // file hasil Download (harus binary/exe mentah)
    ExtraArgs      []string
}
func ApplyAndRestart(opts ApplyOptions) error // sukses = tidak kembali (proses keluar/exec)
```

- [ ] **Step 1: Tulis test yang gagal**

`pkg/updateclient/client_test.go` memakai `httptest.NewServer`:
- `TestCheckSendsVersionAndKey`: handler memeriksa `r.URL.Path == "/api/v1/apps/hris/windows/latest"`, query `current=1.0.0`, header `X-API-Key: upd_x`; balas JSON `has_update=true` + release; `Check` mengembalikan field yang sama.
- `TestCheckNon200`: server balas 404 → error non-nil.
- `TestDownloadVerifiesAndRenames`: server menyajikan byte sesuai SHA-256 & size; `Download` menulis `destPath`, file ada, isi benar, `PreparedUpdate.Version` benar, progress callback terpanggil; tidak ada file `.tmp` tersisa.
- `TestDownloadMismatchRemovesTemp`: SHA-256 di metadata berbeda dari isi → error, `destPath` tidak ada, `.tmp` tidak ada.
- `TestDownloadResolvesRelativeURL`: `download_url` relatif `/api/...` + `BaseURL` server → diunduh dengan header key.

- [ ] **Step 2: Jalankan test (FAIL)**

Run: `go test ./pkg/updateclient/ -v`

- [ ] **Step 3: Implementasi `client.go`**

- `Check`: `strings.TrimRight(cfg.BaseURL, "/") + "/api/v1/apps/" + url.PathEscape(slug) + "/" + url.PathEscape(platform) + "/latest?current=" + url.QueryEscape(CurrentVersion)`; set header `X-API-Key` bila tidak kosong; non-200 → `fmt.Errorf("update check failed: HTTP %d", resp.StatusCode)`; decode JSON ke `UpdateInfo`.
- `Download`: validasi `info.HasUpdate && info.Release != nil`; URL = `DownloadURL` absolut (`http://`/`https://`) atau `BaseURL + DownloadURL`; GET + header key; non-200 → error; buat parent dir `destPath`; tulis ke `destPath + ".tmp"` sambil hash SHA-256 dan hitung byte (progress tiap chunk/buffer 32KB); error jaringan → hapus tmp; cek ukuran (jika `File.Size > 0` dan beda → error) dan `strings.EqualFold(hex, File.SHA256)` (beda → error); `os.Rename(tmp, destPath)`; sukses → `PreparedUpdate{Version: info.Latest, FilePath: destPath, Release: info.Release}`.
- `apply.go`: hanya berisi `ApplyOptions`.

- [ ] **Step 4: Implementasi apply per-OS**

`apply_windows.go` (`//go:build windows`):
```go
func ApplyAndRestart(opts ApplyOptions) error
```
- `func buildUpdateScript(pid int, exePath, newPath string, args []string) string` — skrip `.bat` yang: loop sampai PID tidak ada (`tasklist /FI "PID eq <pid>" | find "<pid>" >nul`, `if errorlevel 1 goto replace`, `timeout /t 1 /nobreak >nul`, `goto wait`), `move /Y "<newPath>" "<exePath>"`, `start "" "<exePath>" <args ter-quote>`, `del "%~f0"`.
- `ApplyAndRestart`: tulis skrip ke `os.TempDir()/updateserver-restart-<rand>.bat`, jalankan `exec.Command("cmd", "/C", "start", "", "/B", scriptPath)` dengan `SysProcAttr{CreationFlags: 0x00000008}` (DETACHED_PROCESS), lalu `os.Exit(0)`.
- Test `apply_windows_test.go`: `buildUpdateScript(1234, `C:\app\app.exe`, `C:\tmp\new.exe`, []string{"--flag"})` memuat `move /Y`, path di-quote, `start ""`, `--flag`, dan `del`.

`apply_unix.go` (`//go:build !windows`):
- `ApplyAndRestart`: baca `NewBinaryPath`, tulis ke file temp di direktori `ExecutablePath` (`os.CreateTemp(dir, ".update-*")`), `Chmod 0755`, `os.Rename(tmp, ExecutablePath)`, lalu `syscall.Exec(ExecutablePath, append([]string{ExecutablePath}, ExtraArgs...), os.Environ())`.

- [ ] **Step 5: Jalankan test (PASS)**

Run: `go test ./pkg/updateclient/ -v`

- [ ] **Step 6: Commit**

```bash
git add pkg/updateclient
git commit -m "add go update client sdk with background download and apply"
```

---

### Task 11: Dokumentasi & contoh klien

**Files:**
- Create: `README.md`, `docs/client-android.md`, `docs/client-web.md`

**Interfaces:**
- Consumes: semua rute & API dari task sebelumnya.
- Produces: dokumentasi; tidak ada kode baru.

- [ ] **Step 1: Tulis `README.md`**

Isi wajib:
- Cara build (`go build -o updateserver.exe ./cmd/updateserver`) dan menjalankan (`./updateserver.exe`); lokasi `config.json` dan `data/`; password admin dicetak sekali saat pertama jalan dan cara reset (hapus `admin_password_hash` di `config.json` lalu jalankan ulang).
- Ringkasan panel admin (tambah app, upload rilis per platform, jadikan latest, nonaktifkan app, rotasi key, public toggle).
- Referensi singkat API: `GET /healthz`, `GET /api/v1/apps/{slug}/{platform}/latest?current=x.y.z`, `GET /api/v1/apps/{slug}/{platform}/download/{version}`, `GET /web/{slug}/...`; header `X-API-Key`; kode error 400/401/404/409/413.
- Contoh integrasi `pkg/updateclient` (Check saat startup + interval, Download di goroutine, tampilkan tombol "Restart untuk Update" bila siap, panggil `ApplyAndRestart`).
- Cloudflare Tunnel: arahkan public hostname ke `http://127.0.0.1:5454` (contoh ingress `config.yml`: `hostname: update.domainmu.com` → `service: http://127.0.0.1:5454`) dan jalankan `cloudflared tunnel run`.

- [ ] **Step 2: Tulis `docs/client-android.md`**

Langkah: panggil `latest`, bandingkan `versionCode`/semver, unduh APK + verifikasi SHA-256, tampilkan tombol Update, unduh ke cache, buka installer via `FileProvider` + `Intent.ACTION_VIEW` (`application/vnd.android.package-archive`) + `REQUEST_INSTALL_PACKAGES`; sertakan potongan Kotlin singkat.

- [ ] **Step 3: Tulis `docs/client-web.md`**

Langkah: `fetch('/web/<slug>/version.json')` berkala, bandingkan dengan versi di memory; jika beda tampilkan banner "Versi baru tersedia — Muat ulang" → `location.reload()`; sertakan potongan JS singkat.

- [ ] **Step 4: Verifikasi akhir**

Run: `go vet ./...` dan `go test ./...`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add README.md docs/client-android.md docs/client-web.md
git commit -m "add usage docs and android/web client examples"
```

---

## Catatan Eksekusi

- Kerjakan berurutan; tiap task diakhiri `go test ./...` (minimal paket yang diubah) dan commit.
- Jika `go get modernc.org/sqlite` gagal karena jaringan, berhenti dan laporkan ke user sebelum melanjutkan.
- File test yang namanya disebut di task boleh berisi helper bersama; jangan mengubah signature di blok **Interfaces** tanpa memperbarui task sesudahnya.
