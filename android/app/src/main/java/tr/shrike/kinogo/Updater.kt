package tr.shrike.kinogo

import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.OpenableColumns
import android.provider.Settings
import android.widget.Toast
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Apks: downloads an app's APK, checks it (the expected package, a newer version than the one installed, signed with
 * the installed app's key) and hands it to the system's installer, where the viewer confirms. Android asks once to
 * let KinoGo install apps (the app opens that screen and goes on when the viewer comes back). Used for KinoGo's own
 * updates (Updater) and for installing TorrServe, the TorrServer app, on the box (TorrServe).
 *
 * A checked download goes to the installer at once while the app is on the screen (started: a TV's own overlay may
 * pause it while it still shows — a Philips TV did, and the update then waited for no reason). One that cannot go
 * now (the app is away, or waits for the permission) is kept as pending — one per package, in the prefs (path, time, version code) — and installed from resumed(); it
 * expires after PENDING_TTL. Downloads are deleted once installed, and on the next start.
 *
 * The signer check needs an installed app to compare with: the first TorrServe install has nothing to pin offline,
 * so there the system's installer is the only check (TorrServe's own signature is not known to KinoGo).
 */
class Apks(private val activity: Activity) {
    private val prefs = activity.getSharedPreferences("kinogo", Context.MODE_PRIVATE)
    private var resumed = false
    private var visible = false // started and not stopped: on the screen, maybe under another app's window
    private var pausedAt = 0L // when the app last went under another window (the installer's, once it shows)
    private val ui = Handler(Looper.getMainLooper())
    private val loading = HashSet<String>() // packages being downloaded (the UI thread's)
    private val launched = HashMap<String, Pair<File, Long>>() // handed to the installer: file, its version code

    private enum class Result { OK, FAILED, CANCELLED, WRONG_APP, NOT_NEWER, OTHER_SIGNER }

    init {
        cleanup()
    }

    // busy: pkg is being downloaded now
    fun busy(pkg: String) = pkg in loading

    // fetch downloads url and installs it when it is pkg, newer than newerThan (-1: not installed) and signed like
    // the installed one. got — the downloaded APK's version code (when it is pkg); notNewer — instead of the generic
    // "not newer" message.
    fun fetch(title: String, url: String, pkg: String, newerThan: Long,
              got: (Long) -> Unit = {}, notNewer: (() -> Unit)? = null) {
        if (!activity.alive() || pkg in loading) return
        val f = fileFor(pkg)
        if (f == null) {
            toast(R.string.apk_no_storage)
            return
        }
        loading += pkg
        val cancelled = AtomicBoolean(false)
        val dialog = AlertDialog.Builder(activity)
            .setTitle(title)
            .setMessage(activity.getString(R.string.apk_loading, 0))
            .setNegativeButton(R.string.apk_cancel) { _, _ -> cancelled.set(true) }
            .setCancelable(false)
            .show()
        Thread {
            var code = -1L
            val result = try {
                f.parentFile?.mkdirs()
                val c = open(url)
                c.connectTimeout = 15000
                c.readTimeout = 30000
                val total = c.contentLength
                var read = 0L
                var shown = -1
                c.inputStream.use { input ->
                    f.outputStream().use { out ->
                        val buf = ByteArray(64 * 1024)
                        while (!cancelled.get()) {
                            val n = input.read(buf)
                            if (n < 0) break
                            out.write(buf, 0, n)
                            read += n
                            val pct = if (total > 0) (read * 100 / total).toInt() else 0
                            if (pct != shown) {
                                shown = pct
                                activity.runOnUiThread {
                                    if (activity.alive() && dialog.isShowing) dialog.setMessage(activity.getString(R.string.apk_loading, pct))
                                }
                            }
                        }
                    }
                }
                c.disconnect()
                when {
                    cancelled.get() -> Result.CANCELLED
                    total > 0 && read != total.toLong() -> Result.FAILED
                    else -> check(f, pkg, newerThan).also { code = it.second }.first
                }
            } catch (e: Exception) {
                Result.FAILED
            }
            activity.runOnUiThread {
                loading -= pkg
                val alive = activity.alive()
                if (alive && dialog.isShowing) {
                    try {
                        dialog.dismiss()
                    } catch (ignored: Exception) {
                    }
                }
                if (result == Result.OK || result == Result.NOT_NEWER) got(code)
                if (result == Result.OK) {
                    drop(pkg) // a new download: its own time
                    if (alive && (resumed || visible)) install(pkg, f, code) else keep(pkg, f, code)
                    return@runOnUiThread
                }
                f.delete()
                if (!alive) return@runOnUiThread
                when (result) {
                    Result.FAILED -> toast(R.string.apk_failed)
                    Result.WRONG_APP -> toast(R.string.apk_wrong)
                    Result.NOT_NEWER -> notNewer?.invoke() ?: toast(R.string.apk_not_newer)
                    Result.OTHER_SIGNER -> toast(R.string.apk_signer)
                    else -> {}
                }
            }
        }.start()
    }

    // resumed: the app is in front again — back from the installer, from the screen that lets KinoGo install apps,
    // or a download finished while it was away: install what is pending (KinoGo's own update first, one at a time)
    fun resumed() {
        resumed = true
        val done = launched.entries.iterator()
        while (done.hasNext()) {
            val (pkg, p) = done.next()
            if (installed(activity, pkg) >= p.second) {
                p.first.delete()
                done.remove()
            }
        }
        val next = pending().firstOrNull() ?: return
        // waiting for the permission: asked once (install() did, or does now for a download that ended in the
        // background); until the viewer allows it, the download just waits
        if (needsPermission() && pendingJson().optJSONObject(next.first)?.optBoolean("asked") == true) return
        drop(next.first)
        install(next.first, next.second, next.third)
    }

    fun paused() {
        resumed = false
        pausedAt = SystemClock.uptimeMillis()
    }

    fun started() {
        visible = true
    }

    fun stopped() {
        visible = false
    }

    // ---- pending installs: {pkg: {"path", "at", "code"}} in the prefs ----

    private fun pendingJson(): JSONObject = try {
        JSONObject(prefs.getString(PENDING, null) ?: "{}")
    } catch (e: Exception) {
        JSONObject()
    }

    // keep: f waits — for the app to come to the front, or (asked) for the permission to install apps
    private fun keep(pkg: String, f: File, code: Long, asked: Boolean = false) {
        val all = pendingJson()
        val at = all.optJSONObject(pkg)?.takeIf { it.optString("path") == f.path }?.optLong("at")
            ?: System.currentTimeMillis()
        all.put(pkg, JSONObject().put("path", f.path).put("at", at).put("code", code).put("asked", asked))
        prefs.edit().putString(PENDING, all.toString()).apply()
    }

    private fun drop(pkg: String) {
        val all = pendingJson()
        all.remove(pkg)
        prefs.edit().putString(PENDING, all.toString()).apply()
    }

    // pending: the fresh pending installs (pkg, file, code), KinoGo's own first; expired, missing or already
    // installed ones are dropped
    private fun pending(): List<Triple<String, File, Long>> {
        val all = pendingJson()
        val out = ArrayList<Triple<String, File, Long>>()
        var changed = false
        val now = System.currentTimeMillis()
        for (pkg in all.keys().asSequence().toList()) {
            val p = all.optJSONObject(pkg)
            val f = File(p?.optString("path") ?: "")
            val code = p?.optLong("code", -1) ?: -1
            val fresh = p != null && now - p.optLong("at") in 0..PENDING_TTL
            if (!fresh || !f.isFile || installed(activity, pkg) >= code) {
                if (p != null && f.path.isNotEmpty()) f.delete()
                all.remove(pkg)
                changed = true
                continue
            }
            out += Triple(pkg, f, code)
        }
        if (changed) prefs.edit().putString(PENDING, all.toString()).apply()
        return out.sortedBy { if (it.first == activity.packageName) 0 else 1 }
    }

    // cleanup: on start, delete old downloads that are not pending (installed, refused, or left behind)
    private fun cleanup() {
        val keep = pending().map { it.second.canonicalPath }.toSet()
        val now = System.currentTimeMillis()
        val dirs = listOfNotNull(File(activity.cacheDir, "update"),
            if (Build.VERSION.SDK_INT < 24) activity.externalCacheDir?.let { File(it, "update") } else null)
        for (dir in dirs) {
            for (f in dir.listFiles() ?: continue) {
                // a download younger than PENDING_TTL may still be running in a previous instance
                if (f.canonicalPath !in keep && now - f.lastModified() > PENDING_TTL) f.delete()
            }
        }
    }

    // ---- checks ----

    // check: the file is pkg, newer than newerThan and, when pkg is installed, signed with its key; and its code
    @Suppress("DEPRECATION")
    private fun check(f: File, pkg: String, newerThan: Long): Pair<Result, Long> {
        val pm = activity.packageManager
        val info = pm.getPackageArchiveInfo(f.path, SIGS) ?: return Result.WRONG_APP to -1L
        val code = if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()
        if (info.packageName != pkg) return Result.WRONG_APP to -1L
        if (code <= newerThan) return Result.NOT_NEWER to code
        val have = try {
            pm.getPackageInfo(pkg, SIGS)
        } catch (e: PackageManager.NameNotFoundException) {
            null
        }
        if (have != null) {
            val want = signers(have, current = true)
            if (want.isEmpty() || !signers(info, current = false).containsAll(want)) return Result.OTHER_SIGNER to code
        }
        return Result.OK to code
    }

    // ---- installing ----

    private fun needsPermission() = Build.VERSION.SDK_INT >= 26 && !activity.packageManager.canRequestPackageInstalls()

    private fun install(pkg: String, f: File, code: Long) {
        if (!f.isFile) return
        if (needsPermission()) {
            keep(pkg, f, code, asked = true)
            toast(R.string.apk_allow)
            askPermission()
            return
        }
        val uri = if (Build.VERSION.SDK_INT >= 24) Uri.parse("content://${activity.packageName}.update/${f.name}") else {
            f.setReadable(true, false)
            Uri.fromFile(f)
        }
        val i = Intent(Intent.ACTION_VIEW).setDataAndType(uri, APK)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        try {
            activity.startActivity(i)
            launched[pkg] = f to code
        } catch (e: ActivityNotFoundException) {
            f.delete()
            toast(R.string.apk_no_installer)
            return
        }
        // the installer did not come up: a Philips TV (Android 9) dropped the first start silently and showed it only
        // when asked again. The app never went under its window in INSTALLER_WAIT: started once more
        val at = SystemClock.uptimeMillis()
        ui.postDelayed({
            if (activity.alive() && visible && pausedAt < at && f.isFile && launched[pkg]?.first == f) {
                try {
                    activity.startActivity(i)
                } catch (e: Exception) {
                }
            }
        }, INSTALLER_WAIT)
    }

    // askPermission: the screen that lets KinoGo install apps; some boxes have none — then the security settings, or
    // at least where to look
    private fun askPermission() {
        try {
            activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + activity.packageName)))
            return
        } catch (e: Exception) {
        }
        try {
            activity.startActivity(Intent(Settings.ACTION_SECURITY_SETTINGS))
        } catch (e: Exception) {
            toast(R.string.apk_allow_where)
        }
    }

    // fileFor: where a download goes — the app's cache, served to the installer by UpdateProvider; before Android 7
    // (no content URIs for the installer) the external cache, which the installer can read; null — there is none
    private fun fileFor(pkg: String): File? {
        val dir = if (Build.VERSION.SDK_INT >= 24) activity.cacheDir else activity.externalCacheDir ?: return null
        return File(File(dir, "update"), "$pkg.apk")
    }

    private fun toast(id: Int) = Toast.makeText(activity, id, Toast.LENGTH_LONG).show()

    companion object {
        const val APK = "application/vnd.android.package-archive"
        private const val PENDING = "apk_pending"
        private const val PENDING_TTL = 10 * 60_000L
        private const val INSTALLER_WAIT = 4000L

        @Suppress("DEPRECATION")
        private val SIGS = if (Build.VERSION.SDK_INT >= 28) {
            PackageManager.GET_SIGNING_CERTIFICATES or PackageManager.GET_SIGNATURES
        } else {
            PackageManager.GET_SIGNATURES
        }

        fun open(url: String): HttpURLConnection {
            val c = URL(url).openConnection() as HttpURLConnection
            c.connectTimeout = 10000
            c.readTimeout = 10000
            c.setRequestProperty("User-Agent", "KinoGo/${BuildConfig.VERSION_NAME}")
            return c
        }

        // installed: the version code of an installed app, -1 when there is none
        @Suppress("DEPRECATION")
        fun installed(context: Context, pkg: String): Long = try {
            val info = context.packageManager.getPackageInfo(pkg, 0)
            if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()
        } catch (e: PackageManager.NameNotFoundException) {
            -1
        }

        // signers: SHA-256 of the signing certificates — current: the ones signing it now; else also its past ones
        // (a key rotated with a lineage still matches the installed app's key)
        @Suppress("DEPRECATION")
        private fun signers(info: PackageInfo, current: Boolean): Set<String> {
            val out = HashSet<String>()
            if (Build.VERSION.SDK_INT >= 28) {
                info.signingInfo?.let { s ->
                    val list = if (current || s.hasMultipleSigners()) s.apkContentsSigners else s.signingCertificateHistory
                    list?.forEach { out += sha256(it.toByteArray()) }
                }
            }
            if (out.isEmpty()) info.signatures?.forEach { out += sha256(it.toByteArray()) }
            return out
        }

        private fun sha256(b: ByteArray): String =
            MessageDigest.getInstance("SHA-256").digest(b).joinToString("") { "%02x".format(it) }
    }
}

/**
 * Updates from the GitHub releases this build came from (BuildConfig.UPDATE_REPO; a debug build and a local build
 * without -PupdateRepo have none). The latest release's tag is read from github.com's own redirect
 * (…/releases/latest → …/releases/tag/v0.4.3, following at most 2 more redirects, e.g. a renamed repository: no API,
 * no rate limit); its kinogo.apk goes through Apks. Only vX.Y.Z tags count (a prerelease, v0.5.0-rc1, is never
 * "latest" and is skipped anyway). Checked on start at most every 6 hours; "Позже" leaves that version alone for a
 * day; the app's menu and Settings → О программе check at once.
 */
class Updater(private val activity: Activity, private val apks: Apks) {
    private val prefs = activity.getSharedPreferences("kinogo", Context.MODE_PRIVATE)
    @Volatile private var busy = false

    fun enabled() = BuildConfig.UPDATE_REPO.isNotEmpty()

    // auto: the check on start, unless one was made lately
    fun auto() {
        if (enabled() && System.currentTimeMillis() - prefs.getLong("update_checked", 0) > 6 * HOUR) check(false)
    }

    // check: is there a newer release? manual — the viewer asked: say so when there is none
    fun check(manual: Boolean) {
        if (!activity.alive()) return
        if (!enabled()) {
            if (manual) toast(activity.getString(R.string.update_off))
            return
        }
        if (busy || apks.busy(activity.packageName)) return
        busy = true
        Thread {
            val tag = try {
                latestTag()
            } catch (e: Exception) {
                null
            }
            if (tag != null) prefs.edit().putLong("update_checked", System.currentTimeMillis()).apply()
            activity.runOnUiThread {
                busy = false
                if (!activity.alive()) return@runOnUiThread
                when {
                    tag == null -> if (manual) toast(activity.getString(R.string.apk_failed))
                    codeOf(tag) <= BuildConfig.VERSION_CODE ->
                        if (manual) toast(activity.getString(R.string.update_latest, BuildConfig.VERSION_NAME))
                    !manual && prefs.getString("update_skip", "") == tag &&
                        System.currentTimeMillis() - prefs.getLong("update_skip_at", 0) < DAY -> {}
                    else -> offer(tag)
                }
            }
        }.start()
    }

    // latestTag: the tag …/releases/latest redirects to (directly or after at most 2 more redirects)
    private fun latestTag(): String? {
        var url = URL("https://github.com/${BuildConfig.UPDATE_REPO}/releases/latest")
        repeat(3) {
            val c = Apks.open(url.toString())
            c.instanceFollowRedirects = false
            val loc = try {
                c.getHeaderField("Location")
            } finally {
                c.disconnect()
            } ?: return null
            val next = URL(url, loc)
            if (next.protocol != "https") return null
            Regex("/releases/tag/([^/?#]+)$").find(next.path)?.let { return it.groupValues[1] }
            url = next
        }
        return null
    }

    private fun offer(tag: String) {
        val title = activity.getString(R.string.update_title, tag.removePrefix("v"))
        AlertDialog.Builder(activity)
            .setTitle(title)
            .setMessage(activity.getString(R.string.update_text, BuildConfig.VERSION_NAME))
            .setPositiveButton(R.string.update_go) { _, _ ->
                apks.fetch(title, "https://github.com/${BuildConfig.UPDATE_REPO}/releases/download/$tag/kinogo.apk",
                    activity.packageName, BuildConfig.VERSION_CODE.toLong())
            }
            .setNegativeButton(R.string.update_later) { _, _ ->
                prefs.edit().putString("update_skip", tag).putLong("update_skip_at", System.currentTimeMillis()).apply()
            }
            .show()
    }

    private fun toast(s: String) = Toast.makeText(activity, s, Toast.LENGTH_LONG).show()

    companion object {
        private const val HOUR = 3600_000L
        private const val DAY = 24 * HOUR

        // codeOf: the version code a release tag stands for (v1.2.3 → 10000 + 10203), as build.gradle counts it;
        // 0 — not a release tag (v0.5.0-rc1 and other prereleases, or a minor/patch of 100 and more, which the
        // scheme cannot tell apart: 0.4.100 would be 0.5.0)
        fun codeOf(tag: String): Int {
            val m = Regex("^v?(\\d{1,4})\\.(\\d{1,2})\\.(\\d{1,2})$").find(tag) ?: return 0
            val (a, b, c) = m.destructured
            return 10000 + a.toInt() * 10000 + b.toInt() * 100 + c.toInt()
        }
    }
}

/**
 * TorrServe — the TorrServer app (github.com/YouROK/TorrServe, its MatriX line: the TorrServer most people run) —
 * installed on the box from KinoGo: its latest MatriX release's APK through Apks. TorrServe then downloads and runs
 * TorrServer itself; the page finds it at 127.0.0.1:8090 and makes it this device's TorrServer.
 *
 * A release's tag number says nothing reliable about its APK's version code, so whether it is newer is decided after
 * the download (Apks checks the APK's own code); the code a tag turned out to have is remembered, so pressing again
 * while that tag is still the newest and installed does not download it again.
 */
class TorrServe(private val activity: Activity, private val apks: Apks) {
    private val prefs = activity.getSharedPreferences("kinogo", Context.MODE_PRIVATE)
    @Volatile private var busy = false

    // state: {"installed": version code or -1, "name": its version}
    fun state(): String {
        val code = Apks.installed(activity, PKG)
        val name = try {
            activity.packageManager.getPackageInfo(PKG, 0).versionName ?: ""
        } catch (e: PackageManager.NameNotFoundException) {
            ""
        }
        return JSONObject().put("installed", code).put("name", name).toString()
    }

    // install: the latest release (an update when an older one is there; "the newest already" — said so)
    fun install() {
        if (!activity.alive() || busy || apks.busy(PKG)) return
        busy = true
        Thread {
            val rel = try {
                latest()
            } catch (e: Exception) {
                null
            }
            activity.runOnUiThread {
                busy = false
                if (!activity.alive()) return@runOnUiThread
                val have = Apks.installed(activity, PKG)
                val latest = {
                    Toast.makeText(activity, activity.getString(R.string.ts_latest, rel?.first ?: ""), Toast.LENGTH_LONG).show()
                    open()
                }
                when {
                    rel == null -> Toast.makeText(activity, R.string.apk_failed, Toast.LENGTH_LONG).show()
                    have >= 0 && prefs.getString("ts_tag", "") == rel.first && prefs.getLong("ts_code", Long.MAX_VALUE) <= have -> latest()
                    else -> apks.fetch(activity.getString(R.string.ts_title, rel.first), rel.second, PKG, have,
                        got = { code -> prefs.edit().putString("ts_tag", rel.first).putLong("ts_code", code).apply() },
                        notNewer = { latest() })
                }
            }
        }.start()
    }

    // open: TorrServe's own screen (there the viewer installs and starts TorrServer the first time)
    fun open(): Boolean {
        if (!activity.alive()) return false
        val pm = activity.packageManager
        val i = pm.getLeanbackLaunchIntentForPackage(PKG) ?: pm.getLaunchIntentForPackage(PKG) ?: return false
        return try {
            activity.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            true
        } catch (e: ActivityNotFoundException) {
            false
        }
    }

    // latest: (tag, APK url) of the newest MatriX release — GitHub's API (the repository also has other lines, so
    // "latest" alone would not do; once per press, well within its limits). The APK is the release's asset named
    // like TorrServe's (…TorrServe….apk), served from the repository's own release downloads.
    private fun latest(): Pair<String, String>? {
        val c = Apks.open("https://api.github.com/repos/$REPO/releases?per_page=20")
        c.setRequestProperty("Accept", "application/vnd.github+json")
        val list = try {
            JSONArray(c.inputStream.bufferedReader().readText())
        } finally {
            c.disconnect()
        }
        val prefix = "https://github.com/$REPO/releases/download/"
        for (i in 0 until list.length()) {
            val r = list.getJSONObject(i)
            val tag = r.optString("tag_name")
            if (!Regex("^MatriX\\.\\d+").containsMatchIn(tag)) continue
            if (r.optBoolean("prerelease") || r.optBoolean("draft")) continue
            val assets = r.optJSONArray("assets") ?: continue
            val apks = (0 until assets.length()).map { assets.getJSONObject(it) }.filter {
                val name = it.optString("name")
                name.endsWith(".apk", true) && name.contains("TorrServe", true) &&
                    it.optString("browser_download_url").startsWith(prefix, true)
            }
            // a release may carry a debug build beside the real one
            val a = apks.firstOrNull { !it.optString("name").contains("debug", true) } ?: apks.firstOrNull() ?: continue
            return tag.removeSuffix(".Client") to a.optString("browser_download_url")
        }
        return null
    }

    companion object {
        const val PKG = "ru.yourok.torrserve"
        private const val REPO = "YouROK/TorrServe"
    }
}

/** UpdateProvider gives the system's installer a downloaded APK (content://<package>.update/<file>.apk). */
class UpdateProvider : ContentProvider() {
    private fun file(uri: Uri): File {
        val dir = File(context!!.cacheDir, "update")
        val f = File(dir, uri.lastPathSegment ?: "")
        if (f.parentFile?.canonicalPath != dir.canonicalPath || !f.name.endsWith(".apk")) throw SecurityException("not an update")
        return f
    }

    override fun onCreate() = true

    override fun getType(uri: Uri) = Apks.APK

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor =
        ParcelFileDescriptor.open(file(uri), ParcelFileDescriptor.MODE_READ_ONLY)

    override fun query(uri: Uri, projection: Array<out String>?, selection: String?, args: Array<out String>?, sort: String?): Cursor {
        val f = file(uri)
        val c = MatrixCursor(arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE))
        c.addRow(arrayOf<Any>(f.name, f.length()))
        return c
    }

    override fun insert(uri: Uri, values: ContentValues?): Uri? = null
    override fun delete(uri: Uri, selection: String?, args: Array<out String>?) = 0
    override fun update(uri: Uri, values: ContentValues?, selection: String?, args: Array<out String>?) = 0
}
