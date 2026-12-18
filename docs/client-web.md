# Klien Web

Build web diunggah sebagai `.zip` ke panel admin dan disajikan server di `/web/<slug>/`.
Server menulis `/web/<slug>/version.json` (`{"version":"1.2.0","published_at":"..."}`) setiap kali
build baru di-deploy atau di-rollback.

Browser tidak mengganti dirinya sendiri; cukup tampilkan banner "Muat ulang" saat versi di server
berbeda dari versi yang dimuat halaman.

## Snippet JavaScript

```html
<div id="update-banner" hidden
     style="position:fixed;bottom:16px;left:50%;transform:translateX(-50%);background:#2457d6;color:#fff;padding:10px 16px;border-radius:8px;font-family:system-ui;z-index:9999">
  Versi baru tersedia.
  <button id="update-reload" style="margin-left:8px;padding:4px 10px;cursor:pointer">Muat ulang</button>
</div>

<script>
(function () {
  const SLUG = 'hris';               // slug aplikasi di panel admin
  const CURRENT_VERSION = '1.0.0';   // isi dengan versi build saat ini (inject saat build / build-time constant)
  const CHECK_INTERVAL_MS = 60_000;

  async function checkVersion() {
    try {
      const res = await fetch('/web/' + SLUG + '/version.json', { cache: 'no-store' });
      if (!res.ok) return;
      const data = await res.json();
      if (data.version && data.version !== CURRENT_VERSION) {
        document.getElementById('update-banner').hidden = false;
      }
    } catch (e) {
      // abaikan gangguan jaringan sementara
    }
  }

  document.getElementById('update-reload').addEventListener('click', function () {
    // Build baru berada di URL yang sama; reload mengambil file terbaru.
    location.reload();
  });

  // Cek saat halaman dibuka, saat tab kembali fokus, dan berkala.
  checkVersion();
  setInterval(checkVersion, CHECK_INTERVAL_MS);
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden) checkVersion();
  });
})();
</script>
```

Catatan:

- Ganti variabel `CURRENT_VERSION` dengan versi build yang sedang berjalan. Cara termudah: tulis
  `<meta name="app-version" content="1.0.0">` saat build lalu baca lewat JS.
- Jika versi sama tetapi user ingin memastikan file terbaru, tombol reload bisa diganti
  `location.reload(true)` atau menambahkan query cache-buster pada permintaan aset.
- Aplikasi web yang perlu akses privat: lindungi `/web/<slug>/` dengan Cloudflare Access.
  Endpoint `/api/v1/...` tetap mengikuti setelan `Publik`/API key aplikasi.
