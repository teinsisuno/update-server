# Klien Android

Alur: cek `latest` → bila ada versi lebih baru, tampilkan tombol Update → unduh APK, verifikasi
SHA-256, lalu buka dialog pemasangan Android. Android tidak mengizinkan pemasangan APK tanpa
persetujuan user; user cukup menekan "Install" pada dialog yang muncul.

## 1. Izin & FileProvider

Tambahkan di `AndroidManifest.xml`:

```xml
<uses-permission android:name="android.permission.INTERNET"/>
<uses-permission android:name="android.permission.REQUEST_INSTALL_PACKAGES"/>

<application>
  <provider
      android:name="androidx.core.content.FileProvider"
      android:authorities="${applicationId}.updates"
      android:exported="false"
      android:grantUriPermissions="true">
    <meta-data
        android:name="android.support.FILE_PROVIDER_PATHS"
        android:resource="@xml/update_paths"/>
  </provider>
</application>
```

`res/xml/update_paths.xml`:

```xml
<?xml version="1.0" encoding="utf-8"?>
<paths>
  <cache-path name="updates" path="updates/"/>
</paths>
```

## 2. Cek & unduh (Kotlin, OkHttp + org.json)

```kotlin
data class UpdateFile(val name: String, val size: Long, val sha256: String, val downloadUrl: String)

fun checkUpdate(ctx: Context, baseUrl: String, slug: String, apiKey: String, currentVersion: String): Pair<String, UpdateFile>? {
    val client = OkHttpClient()
    val url = "$baseUrl/api/v1/apps/$slug/android/latest?current=$currentVersion"
    val req = Request.Builder().url(url).header("X-API-Key", apiKey).build()
    client.newCall(req).execute().use { resp ->
        if (!resp.isSuccessful) return null
        val json = JSONObject(resp.body!!.string())
        if (!json.optBoolean("has_update")) return null
        val rel = json.getJSONObject("release")
        val f = rel.getJSONObject("file")
        val file = UpdateFile(f.getString("name"), f.getLong("size"), f.getString("sha256"), f.getString("download_url"))
        return rel.getString("version") to file
    }
}

fun downloadApk(ctx: Context, baseUrl: String, apiKey: String, file: UpdateFile, onReady: (File) -> Unit) {
    val dir = File(ctx.cacheDir, "updates").apply { mkdirs() }
    val dest = File(dir, file.name)
    val url = if (file.downloadUrl.startsWith("http")) file.downloadUrl else baseUrl + file.downloadUrl
    val req = Request.Builder().url(url).header("X-API-Key", apiKey).build()
    OkHttpClient().newCall(req).execute().use { resp ->
        if (!resp.isSuccessful) return
        val tmp = File(dir, file.name + ".tmp")
        resp.body!!.byteStream().use { input -> tmp.outputStream().use { input.copyTo(it) } }
        val digest = MessageDigest.getInstance("SHA-256").digest(tmp.readBytes())
        val hex = digest.joinToString("") { "%02x".format(it) }
        if (!hex.equals(file.sha256, ignoreCase = true) || tmp.length() != file.size) {
            tmp.delete()
            return
        }
        tmp.renameTo(dest)
        onReady(dest)
    }
}
```

Jalankan cek di background thread (mis. `Thread { ... }` atau coroutine `Dispatchers.IO`), lalu tampilkan
tombol Update di UI.

## 3. Pasang APK

```kotlin
fun installApk(ctx: Context, apk: File) {
    if (!ctx.packageManager.canRequestPackageInstalls()) {
        // Arahkan user ke Settings → Install unknown apps untuk aplikasi ini.
        val intent = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${ctx.packageName}"))
        ctx.startActivity(intent)
        return
    }
    val uri = FileProvider.getUriForFile(ctx, "${ctx.packageName}.updates", apk)
    val intent = Intent(Intent.ACTION_VIEW).apply {
        setDataAndType(uri, "application/vnd.android.package-archive")
        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    ctx.startActivity(intent)
}
```

Saat user klik Update: panggil `downloadApk`, lalu di callback tampilkan progres/pindah ke
`installApk`. Pastikan `versionCode` APK baru lebih tinggi dari yang terpasang.
