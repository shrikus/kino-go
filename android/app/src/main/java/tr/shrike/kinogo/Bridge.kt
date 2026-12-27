package tr.shrike.kinogo

import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.net.Uri
import android.os.Build
import android.webkit.JavascriptInterface
import android.widget.Toast
import org.json.JSONObject

/**
 * window.AndroidJS — what the web client calls on a TV box:
 *   openPlayer(url, json)   hand a stream to a player app ({"title": "...", "position": seconds to start at, "subs":
 *                           [{url, name}] the torrent's subtitle files of this video, "playlist": [{url, name}] the
 *                           series' episodes in order, this one among them}); the first time it asks which player and
 *                           remembers it. Each player gets them as it reads them, as Lampa's app does: the start
 *                           (MX, VLC, Just Player, mpv, ViMu, UPlayer, the rest), the subtitles (MX, Just Player, mpv,
 *                           DDD, ViMu), the episodes (MX and DDD: their next and previous; ViMu, UPlayer: their own
 *                           lists; MX's, DDD's and ViMu's result names the one it stopped on)
 *                           marks: [{type, start, end}] in seconds — the intro, recap and credits, to mpvNova
 *   takesMarks()            true: the player the video would go to takes marks (mpvNova: chosen, or on the choice)
 *   playerResults()         true: when the player closes, the page hears of it — window.kgPlayerDone({ok, elapsed,
 *                           position?, duration?, end?}): seconds in the player, where it stopped and how long the
 *                           video is (when the player says: MX, VLC, Vimu, Just Player…), end "playback_completion"
 *                           when it played to the end, url — the video it stopped on (its episodes). Older apps
 *                           lack it: the page then knows nothing back
 *   takePlayerResult()      that result as JSON when no player screen took it (the page reloaded or KinoGo restarted
 *                           while the player played; window.kgPlayerLate() says one is waiting) — once; "" — none
 *   clearDefaultPlayer()    forget the remembered player (Settings -> Player in the client)
 *   exit()                  close the app
 *   checkUpdate()           look for a newer app now (Settings -> О программе), as the app's menu does
 *   updatesEnabled()        whether this build updates itself (false: a debug build, a build without a repository) —
 *                           the client shows «Проверить обновления» only then
 *   torrServe()             TorrServe (the TorrServer app) on this box: {"installed": version code or -1, "name"}
 *   installTorrServe()      download TorrServe's latest release and install (or update) it
 *   openTorrServe()         open TorrServe (true when it is there) — where TorrServer is installed and started
 *   shareTorrServer(name, url)  show TorrServe a TorrServer by its https address (a rented one, the viewer's key in it) and
 *                           open TorrServe: its search finds it under that name (TorrServerShare); true when opened
 *   findTorrServers(cb)     look for TorrServers on the box and its home network; calls window[cb](list) with
 *                           [{"url", "version", "login"}]
 *   openYoutube(urlOrId)    a YouTube video (https://www.youtube.com/watch?v=ID, youtu.be/ID or the bare ID) in the
 *                           YouTube app (or whatever opens YouTube links); true when an app took it
 *   openUrl(url)            an http(s) link in another app (a browser); true when an app took it, else the app
 *                           shows a toast (a TV box often has no browser: the client may show the link instead)
 * Only the configured server's own pages get answers: any other page (the WebView never shows one on purpose, see
 * MainActivity's routing) finds the calls doing nothing. A limit: the check sees the main frame's URL only — an
 * iframe from another site inside the server's page passes it (the client embeds YouTube's player for trailers), so
 * no call here may do more than such a frame could be let do: streams and links http(s) only, installs asked by Android.
 * Calls come on a WebView thread; anything touching the UI goes to the activity's thread.
 */
class Bridge(private val activity: Activity, private val js: (String) -> Unit, private val update: () -> Unit = {},
             private val ts: TorrServe? = null, private val share: TorrServerShare? = null) {
    private val prefs = activity.getSharedPreferences("kinogo", Context.MODE_PRIVATE)

    // the main frame's URL (MainActivity sets it in onPageStarted) and the configured server: read on the WebView's
    // JS thread
    @Volatile var page = ""
    @Volatile var server = ""

    private fun ours() = sameSite(page, server)

    // the player opened last: when (wall clock, ms: its result says how far it got), 0 — none under way; and which
    // (its result read as it writes it). Kept in the preferences too: a box short of memory may kill KinoGo while a
    // heavy video plays, and the result then reaches a new activity
    private var playerAt = prefs.getLong("away_at", 0L)
    private var playerPkg = prefs.getString("away_pkg", "") ?: ""

    // it plays in a task of its own (vlcApart): no result comes, KinoGo in front again is its end (resumed)
    private var apart = false

    @JavascriptInterface
    fun openPlayer(url: String, json: String?) {
        if (!ours()) return
        if (site(url) == null) return ui { notStarted() } // http(s) streams only: no file:, content: or an app's link
        val o = try {
            JSONObject(json ?: "{}")
        } catch (e: Exception) {
            JSONObject()
        }
        val title = o.optString("title")
        val startMs = (o.optDouble("position", 0.0).takeIf { it.isFinite() && it > 0 } ?: 0.0) * 1000
        val extra = Extra(links(o, "subs"), links(o, "playlist"), marks(o))
        ui { play(url, title, startMs.toLong(), extra) }
    }

    // Link: a stream and its name; Extra: what a player may take besides the video — subtitle files, the episodes, the
    // skip markers (mpvNova's JSON, "" — none)
    // (on: the subtitles to start with; subs: an episode's own)
    private data class Link(val url: String, val name: String, val on: Boolean = false, val subs: List<Link> = emptyList())
    private data class Extra(val subs: List<Link> = emptyList(), val playlist: List<Link> = emptyList(),
                             val marks: String = "")

    // links: a list of {url, name} from the page — http(s) streams only
    private fun links(o: JSONObject, key: String): List<Link> {
        val a = o.optJSONArray(key) ?: return emptyList()
        return (0 until a.length()).mapNotNull { i ->
            val x = a.optJSONObject(i) ?: return@mapNotNull null
            val u = x.optString("url")
            if (site(u) == null) null else Link(u, x.optString("name"), x.optBoolean("on"), links(x, "subs"))
        }.take(200)
    }

    // marks: the page's skip markers as mpvNova reads them — [{type, start, end}], seconds
    private fun marks(o: JSONObject): String {
        val a = o.optJSONArray("marks") ?: return ""
        val out = org.json.JSONArray()
        for (i in 0 until minOf(a.length(), 20)) {
            val x = a.optJSONObject(i) ?: continue
            val start = x.optDouble("start")
            val end = x.optDouble("end")
            if (start.isFinite() && end.isFinite() && start >= 0 && end > start) {
                out.put(JSONObject().put("type", x.optString("type")).put("start", start).put("end", end))
            }
        }
        return if (out.length() > 0) out.toString() else ""
    }

    // takesMarks: the page asks for the skip markers only then — the player remembered, else any of the choice
    @JavascriptInterface
    fun takesMarks(): Boolean {
        if (!ours()) return false
        val list = players(intentFor("http://localhost/video.mkv", "")).map { it.activityInfo.packageName }
        val saved = prefs.getString("player", null)
        return if (saved in list) saved == NOVA else NOVA in list
    }

    @JavascriptInterface
    fun playerResults(): Boolean = ours()

    // takePlayerResult: the last player's result the page has not taken (its player screen was gone: the page
    // reloaded, KinoGo restarted meanwhile) — once, then forgotten; "" — none
    @JavascriptInterface
    fun takePlayerResult(): String {
        if (!ours()) return ""
        val r = prefs.getString("player_result", null) ?: return ""
        prefs.edit().remove("player_result").apply()
        return r
    }

    // playerDone: the player closed (MainActivity's onActivityResult) — the page hears where it stopped
    @Suppress("DEPRECATION")
    fun playerDone(code: Int, data: Intent?) {
        if (playerAt == 0L) return
        val blind = apart
        apart = false
        val secs = ((System.currentTimeMillis() - playerAt) / 1000).coerceAtLeast(0)
        playerAt = 0L
        prefs.edit().remove("away_at").remove("away_pkg").apply()
        val o = JSONObject().put("ok", code == Activity.RESULT_OK).put("elapsed", secs).put("at", System.currentTimeMillis())
        if (blind) o.put("blind", true)
        // the player's answer read with care: a bundle with a class of the player's own fails to unparcel (Android
        // before 13 throws) — then what is known without it
        try {
            val b = data?.extras
            // milliseconds under any of the names players use (an Int or a Long)
            fun ms(vararg keys: String): Long? = keys.firstNotNullOfOrNull { k -> (b?.get(k) as? Number)?.toLong()?.takeIf { it > 0 } }
            val pos = ms("position", "extra_position")
            val dur = ms("duration", "extra_duration")
            pos?.let { o.put("position", it / 1000.0) }
            dur?.let { o.put("duration", it / 1000.0) }
            // DDD Player says "completion" (or "user") where MX says "playback_completion"
            val end = data?.getStringExtra("end_by")?.let { if (it == "completion") "playback_completion" else it } ?: if (playedOut(code, data?.action ?: "", pos, dur)) "playback_completion" else null
            end?.let { o.put("end", it) }
            // the video it stopped on (MX's episodes: another than it was given)
            (data?.data?.toString() ?: data?.getStringExtra("extra_uri"))?.takeIf { site(it) != null }?.let { o.put("url", it) }
        } catch (e: RuntimeException) {
            // nothing more than ok and elapsed
        }
        // kept until the page takes it: its player screen (kgPlayerDone) takes it at once; a page without it — reloaded
        // while the player played (its renderer gone), or not loaded yet (KinoGo restarted) — when it is ready
        // (kgPlayerLate, or takePlayerResult at its start)
        prefs.edit().putString("player_result", o.toString()).apply()
        ui {
            if (ours()) js("window.kgPlayerDone ? (AndroidJS.takePlayerResult(), window.kgPlayerDone($o)) : window.kgPlayerLate && window.kgPlayerLate()")
        }
    }

    // resumed: KinoGo is in front again — a player in a task of its own (apart) gives no result: this is its end
    fun resumed() {
        if (apart) playerDone(Activity.RESULT_CANCELED, null)
    }

    // notStarted: no player took the video (none, the choice dismissed, every start failed) — the page hears it at once
    // and leaves its «in the box's player» screen
    private fun notStarted() {
        if (ours()) js("window.kgPlayerDone && window.kgPlayerDone({\"ok\":false,\"elapsed\":0,\"end\":\"cancel\"})")
    }

    // playedOut: the player's own way of saying it played to the end (each its own, as Lampa's app reads them): MX
    // says it in end_by (above); ViMu and most others answer RESULT_FIRST_USER (MX: an error); mpv and DDD give no
    // position and no length; VLC a position without a length
    private fun playedOut(code: Int, action: String, pos: Long?, dur: Long?): Boolean {
        val pkg = playerPkg.lowercase()
        return when {
            action == "com.mxtech.intent.result.VIEW" || pkg in MX -> false
            action == "is.xyz.mpv.MPVActivity.result" || pkg == "is.xyz.mpv" || pkg == "top.rootu.dddplayer" ->
                code == Activity.RESULT_OK && pos == null && dur == null
            action == "org.videolan.vlc.player.result" || pkg.startsWith("org.videolan.vlc") ->
                code == Activity.RESULT_OK && pos != null && dur == null
            // ViMu: 1 — a video played out, 2 — the last of its list (or «next» on it)
            pkg in VIMU -> code == Activity.RESULT_FIRST_USER || code == Activity.RESULT_FIRST_USER + 1
            else -> code == Activity.RESULT_FIRST_USER
        }
    }

    @JavascriptInterface
    fun checkUpdate() {
        if (ours()) ui { update() }
    }

    @JavascriptInterface
    fun updatesEnabled(): Boolean = ours() && BuildConfig.UPDATE_REPO.isNotEmpty()

    @JavascriptInterface
    fun torrServe(): String = (if (ours()) ts?.state() else null) ?: "{\"installed\":-1}"

    @JavascriptInterface
    fun installTorrServe() {
        if (ours()) ui { ts?.install() }
    }

    @JavascriptInterface
    fun openTorrServe(): Boolean {
        val t = ts ?: return false
        if (!ours() || Apks.installed(activity, TorrServe.PKG) < 0) return false
        ui { t.open() }
        return true
    }

    @JavascriptInterface
    fun shareTorrServer(name: String, url: String): Boolean {
        val t = ts ?: return false
        val s = share ?: return false
        if (!ours() || !url.startsWith("https://") || site(url) == null || url.length > 200) return false
        if (Apks.installed(activity, TorrServe.PKG) < 0) return false
        // a service's name holds 63 bytes: 30 letters of ours
        ui { s.start(name.take(30).ifBlank { "KinoGo" }, url); t.open() }
        return true
    }

    @JavascriptInterface
    fun clearDefaultPlayer() {
        if (ours()) prefs.edit().remove("player").apply()
    }

    @JavascriptInterface
    fun findTorrServers(callback: String) {
        if (!ours() || !Regex("^[A-Za-z_$][A-Za-z0-9_$]*$").matches(callback)) return
        Thread {
            val list = org.json.JSONArray()
            for (f in TorrServerScan.scan()) {
                list.put(JSONObject().put("url", f.url).put("version", f.version).put("login", f.login))
            }
            // the page may have gone meanwhile (another site, the app closed)
            ui { if (ours()) js("window['$callback'] && window['$callback']($list)") }
        }.start()
    }

    @JavascriptInterface
    fun exit() {
        if (ours()) ui { activity.finish() }
    }

    @JavascriptInterface
    fun openYoutube(urlOrId: String?): Boolean {
        if (!ours()) return false
        val id = youtubeId(urlOrId ?: "") ?: return false
        return external(listOf(Intent(Intent.ACTION_VIEW, Uri.parse("vnd.youtube:$id")),
            Intent(Intent.ACTION_VIEW, Uri.parse("https://www.youtube.com/watch?v=$id"))), "https://youtu.be/$id")
    }

    @JavascriptInterface
    fun openUrl(url: String?): Boolean {
        if (!ours()) return false
        val u = url ?: return false
        val scheme = Uri.parse(u).scheme?.lowercase()
        if (scheme != "http" && scheme != "https") return false
        return external(listOf(Intent(Intent.ACTION_VIEW, Uri.parse(u))), u)
    }

    // openLink: a link the page navigates to that leaves the server (MainActivity's routing) — another app opens it
    fun openLink(url: String) {
        external(listOf(Intent(Intent.ACTION_VIEW, Uri.parse(url))), url, blind = true)
    }

    // openIntent: an intent:// link (Chrome's syntax) — only as a plain browsable VIEW: no explicit component or
    // selector from the page; its browser_fallback_url when no app takes it
    fun openIntent(url: String) {
        val i = try {
            Intent.parseUri(url, Intent.URI_INTENT_SCHEME)
        } catch (e: Exception) {
            return
        }
        val fallback = i.getStringExtra("browser_fallback_url")
        val safe = Intent(Intent.ACTION_VIEW).apply {
            if (i.type != null) setDataAndType(i.data, i.type) else data = i.data
            i.`package`?.let { setPackage(it) }
            i.getStringExtra("title")?.let { putExtra("title", it) }
        }
        if (safe.data == null) return
        val list = mutableListOf(safe)
        fallback?.takeIf { Uri.parse(it).scheme?.lowercase().let { s -> s == "http" || s == "https" } }
            ?.let { list += Intent(Intent.ACTION_VIEW, Uri.parse(it)) }
        external(list, url, blind = true)
    }

    // external: the first of intents some app takes (a browsable VIEW in a new task); none — a toast with what.
    // Resolved first, to answer whether an app took it (the manifest's <queries> make http(s) and vnd.youtube
    // handlers visible on Android 11+); blind — when nothing resolves (another scheme, which may be invisible to
    // KinoGo), try starting them anyway
    private fun external(intents: List<Intent>, what: String, blind: Boolean = false): Boolean {
        val pm = activity.packageManager
        for (i in intents) i.addCategory(Intent.CATEGORY_BROWSABLE).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val pick = intents.firstOrNull { i ->
            @Suppress("DEPRECATION")
            val r = if (Build.VERSION.SDK_INT >= 33) {
                pm.resolveActivity(i, PackageManager.ResolveInfoFlags.of(PackageManager.MATCH_DEFAULT_ONLY.toLong()))
            } else {
                pm.resolveActivity(i, PackageManager.MATCH_DEFAULT_ONLY)
            }
            r != null && r.activityInfo?.packageName != activity.packageName
        }
        val tries = if (pick != null) listOf(pick) else if (blind) intents else emptyList()
        ui {
            val started = tries.any { i ->
                try {
                    activity.startActivity(i)
                    true
                } catch (e: Exception) {
                    false
                }
            }
            if (!started) Toast.makeText(activity, activity.getString(R.string.no_app, what), Toast.LENGTH_LONG).show()
        }
        return pick != null
    }

    private fun ui(f: () -> Unit) = activity.runOnUiThread { if (activity.alive()) f() }

    // startAt: where the player starts, each as it reads it (Lampa's app: MainActivity.configure…Intent) — ms
    private fun startAt(intent: Intent, pkg: String, ms: Long) {
        val p = pkg.lowercase()
        when {
            p.startsWith("org.videolan.vlc") -> { // a Long, and from_start off (VLC's own resume point else)
                // in a task of its own it never says where it stopped: with nothing known here, its own resume point
                intent.putExtra("from_start", ms <= 0 && !vlcApart(p))
                if (ms > 0) intent.putExtra("position", ms)
            }
            p in VIMU -> if (ms > 0) {
                intent.putExtra("position", ms.toInt())
                intent.putExtra("startfrom", ms.toInt())
                intent.putExtra("forceresume", true)
            }
            p in UPLAYER -> if (ms > 0) intent.putExtra("resume", ms)
            else -> if (ms > 0) intent.putExtra("position", ms.toInt()) // MX, Just Player, mpv, Zidoo and most
        }
    }

    // extras: the subtitle files and the episodes, to the players that take them; VLC takes
    // neither (its subtitles_location is a file of the box's own, never a link)
    private fun extras(intent: Intent, pkg: String, x: Extra) {
        val p = pkg.lowercase()
        val subs = x.subs.map { Uri.parse(it.url) }.toTypedArray<android.os.Parcelable>()
        val subNames = x.subs.mapIndexed { i, s -> s.name.ifEmpty { "Субтитры ${i + 1}" } }.toTypedArray()
        val on = x.subs.filter { it.on }.map { Uri.parse(it.url) }.toTypedArray<android.os.Parcelable>()
        val list = x.playlist.size > 1
        // the one to start with, by the viewer's setting; none — the player's own choice
        if (on.isNotEmpty() && p !in VIMU) intent.putExtra("subs.enable", on)
        when {
            p in MX || p == DDD -> {
                // the episodes, MX's way (DDD Player reads the same keys, as TorrServe hands them)
                if (list) {
                    intent.putExtra("video_list", x.playlist.map { Uri.parse(it.url) }.toTypedArray<android.os.Parcelable>())
                    intent.putExtra("video_list.name", x.playlist.map { it.name }.toTypedArray())
                    intent.putExtra("video_list.filename", x.playlist.map { it.name }.toTypedArray())
                    intent.putExtra("video_list_is_explicit", true)
                    val start = at(intent.data, x.playlist)
                    intent.putExtra("start_index", start) // DDD: when the data matches none
                    // DDD: each episode's subtitles (a Bundle of uris and names)
                    if (p == DDD && x.playlist.any { it.subs.isNotEmpty() }) intent.putParcelableArrayListExtra("video_list.subtitles",
                        ArrayList(x.playlist.map { e ->
                            android.os.Bundle().apply {
                                putParcelableArray("uris", e.subs.map { Uri.parse(it.url) }.toTypedArray<android.os.Parcelable>())
                                putStringArray("names", e.subs.mapIndexed { i, s -> s.name.ifEmpty { "Субтитры ${i + 1}" } }.toTypedArray())
                            }
                        }))
                }
                if (subs.isNotEmpty() && (p in MX || !list)) { // DDD: a single video's (its list takes them per episode)
                    intent.putExtra("subs", subs)
                    intent.putExtra("subs.name", subNames)
                }
            }
            p == "com.brouken.player" -> if (subs.isNotEmpty()) {
                intent.putExtra("subs", subs)
                intent.putExtra("subs.name", subNames)
            }
            p == NOVA -> {
                if (subs.isNotEmpty()) {
                    intent.putExtra("subs", subs)
                    intent.putExtra("subs.name", subNames)
                }
                if (x.marks.isNotEmpty()) intent.putExtra("skip_segments", x.marks)
            }
            // mpv: the files and a place to start do not go together (it fetches the files first and the place comes
            // too late, the film starts over): the place wins
            p == "is.xyz.mpv" -> if (subs.isNotEmpty() && !intent.hasExtra("position")) intent.putExtra("subs", subs)
            // ViMu: its title as forcename; a file list of its own type, the start among them (TorrServe's way) — its
            // playlist activity takes it (start() names it); one subtitle file as forcedsrt, in a list each episode's
            // (asussrtlist, "" — none)
            p in VIMU -> {
                intent.getStringExtra("title")?.let { intent.putExtra("forcename", it) }
                if (list) {
                    val start = at(intent.data, x.playlist)
                    intent.setDataAndType(intent.data, VIMU_LIST)
                    intent.putStringArrayListExtra("asusfilelist", ArrayList(x.playlist.map { it.url }))
                    intent.putStringArrayListExtra("asusnamelist", ArrayList(x.playlist.map { it.name }))
                    intent.putExtra("startindex", start)
                    if (x.playlist.any { it.subs.isNotEmpty() }) intent.putStringArrayListExtra("asussrtlist",
                        ArrayList(x.playlist.map { e -> one(e.subs) }))
                } else if (x.subs.isNotEmpty()) intent.putExtra("forcedsrt", one(x.subs))
            }
            p in UPLAYER -> if (list) {
                intent.getStringExtra("title")?.let { intent.putExtra("playlistTitle", it) }
                intent.putStringArrayListExtra("titleList", ArrayList(x.playlist.map { it.name }))
                intent.putStringArrayListExtra("videoList", ArrayList(x.playlist.map { it.url }))
                intent.putExtra("playlistPosition", at(intent.data, x.playlist))
            }
        }
    }

    // one: the file for a player that takes one — that of the setting, else the first (the page puts Russian ones first)
    private fun one(subs: List<Link>): String = (subs.firstOrNull { it.on } ?: subs.firstOrNull())?.url ?: ""

    // vlcApart: VLC with its TV interface opens its player again as a new task when it is started while something plays
    // there; inside KinoGo's task both windows then close at once. So on a TV it gets a task of its own — and gives no
    // result
    private fun vlcApart(pkg: String): Boolean {
        val pm = activity.packageManager
        return pkg.lowercase().startsWith("org.videolan.vlc") &&
            (pm.hasSystemFeature(PackageManager.FEATURE_LEANBACK) || !pm.hasSystemFeature(PackageManager.FEATURE_TOUCHSCREEN))
    }

    // at: where the video handed is in the episodes — by its TorrServer file index (index=), else its URL; 0 — not found
    private fun at(video: Uri?, list: List<Link>): Int {
        val idx = video?.getQueryParameter("index")
        val i = list.indexOfFirst { l ->
            if (idx != null) Uri.parse(l.url).getQueryParameter("index") == idx else l.url == video?.toString()
        }
        return i.coerceAtLeast(0)
    }

    private fun intentFor(url: String, title: String): Intent =
        Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(Uri.parse(url), "video/*")
            if (title.isNotEmpty()) {
                putExtra("title", title) // MX Player, Vimu, Zidoo and most players
                putExtra(Intent.EXTRA_TITLE, title)
            }
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }

    @Suppress("DEPRECATION")
    private fun players(intent: Intent): List<ResolveInfo> {
        val pm = activity.packageManager
        val list = if (Build.VERSION.SDK_INT >= 33) {
            pm.queryIntentActivities(intent, PackageManager.ResolveInfoFlags.of(PackageManager.MATCH_ALL.toLong()))
        } else if (Build.VERSION.SDK_INT >= 23) {
            pm.queryIntentActivities(intent, PackageManager.MATCH_ALL)
        } else {
            pm.queryIntentActivities(intent, PackageManager.MATCH_DEFAULT_ONLY)
        }
        // every app that takes a video (MATCH_ALL: a player whose filter lacks the DEFAULT category too — it is started
        // by its name), but not those that only take any file: photos, file managers, browsers (as Lampa's app)
        return list.filter { it.activityInfo.packageName != activity.packageName && it.activityInfo.packageName.lowercase() !in NOT_PLAYERS }
            .distinctBy { it.activityInfo.packageName }
    }

    private fun play(url: String, title: String, startMs: Long = 0, extra: Extra = Extra()) {
        val intent = intentFor(url, title)
        val list = players(intent)
        if (list.isEmpty()) {
            Toast.makeText(activity, R.string.no_player, Toast.LENGTH_LONG).show()
            notStarted()
            return
        }
        val saved = prefs.getString("player", null)
        val remembered = list.firstOrNull { it.activityInfo.packageName == saved }
        when {
            remembered != null -> start(intent, remembered, startMs, extra)
            list.size == 1 -> start(intent, list[0], startMs, extra)
            else -> choose(intent, list, startMs, extra)
        }
    }

    // choose asks which player, once: the choice is remembered (Settings -> Player in the client resets it)
    private fun choose(intent: Intent, list: List<ResolveInfo>, startMs: Long, extra: Extra) {
        val pm = activity.packageManager
        val names = list.map { it.loadLabel(pm).toString() }.toTypedArray()
        AlertDialog.Builder(activity)
            .setTitle(R.string.choose_player)
            .setItems(names) { _, i ->
                prefs.edit().putString("player", list[i].activityInfo.packageName).apply()
                start(intent, list[i], startMs, extra)
            }
            .setOnCancelListener { notStarted() } // Back on the choice: nothing plays
            .show()
    }

    private fun start(intent: Intent, player: ResolveInfo, startMs: Long, extra: Extra) {
        val pkg = player.activityInfo.packageName
        startAt(intent, pkg, startMs)
        extras(intent, pkg, extra)
        // for a result (a new task would answer at once, empty): where the player stopped comes back to the page
        val own = vlcApart(pkg)
        if (!own) intent.flags = intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK.inv()
        intent.putExtra("return_result", true) // MX Player answers only when asked
        // a player whose link handler is not the player (VLC's StartActivity: until VLC has its all-files permission it
        // sends the viewer to that setting instead of playing — on a TV box often a screen that is not there, and VLC
        // just closes: «VLC does not start»): its player itself, as VLC's documentation says; it plays at once
        // ViMu's list (its own type) goes to its playlist activity, not to the player the video resolved to (that one
        // plays the one video alone)
        val direct = if (pkg.lowercase() in VIMU && intent.type == VIMU_LIST) VIMU_PLAYLIST else PLAYER_ACTIVITY[pkg]
        val tries = listOfNotNull(direct, player.activityInfo.name)
        for ((i, cls) in tries.withIndex()) {
            intent.setClassName(pkg, cls)
            try {
                if (own) activity.startActivity(intent) else activity.startActivityForResult(intent, REQ_PLAYER)
                apart = own
                playerAt = System.currentTimeMillis()
                playerPkg = pkg
                prefs.edit().putLong("away_at", playerAt).putString("away_pkg", pkg).remove("player_result").apply()
                return
            } catch (e: ActivityNotFoundException) {
                if (i == tries.lastIndex) break
            } catch (e: SecurityException) {
                if (i == tries.lastIndex) break // another version that keeps it closed: its handler, as before
            }
        }
        prefs.edit().remove("player").apply()
        Toast.makeText(activity, R.string.no_player, Toast.LENGTH_LONG).show()
        notStarted()
    }

    companion object {
        const val REQ_PLAYER = 7101

        private val MX = setOf("com.mxtech.videoplayer.ad", "com.mxtech.videoplayer.pro", "com.mxtech.videoplayer.beta")
        private val VIMU = setOf("net.gtvbox.videoplayer", "net.gtvbox.vimuhd", "net.gtvbox.vimu")
        private const val VIMU_LIST = "application/vnd.gtvbox.filelist"
        private const val VIMU_PLAYLIST = "net.gtvbox.videoplayer.PlaylistManagerActivity"
        private const val NOVA = "app.mpvnova.player"
        private const val DDD = "top.rootu.dddplayer"
        private val UPLAYER = setOf("com.uapplication.uplayer", "com.uapplication.uplayer.beta")

        // NOT_PLAYERS: apps that take a video as they take any file — not offered as a player (Lampa's app's list)
        private val NOT_PLAYERS = setOf(
            "com.android.tv.frameworkpackagestubs", "com.google.android.tv.frameworkpackagestubs", "com.google.android.apps.photos",
            "com.estrongs.android.pop", "com.estrongs.android.pop.pro", "com.ghisler.android.totalcommander",
            "com.instantbits.cast.webvideo", "com.lonelycatgames.xplore", "com.mixplorer.silver", "nextapp.fx",
            "org.droidtv.contentexplorer", "pl.solidexplorer2", "com.opera.browser", "com.tcl.browser",
        )

        // PLAYER_ACTIVITY: players whose VIEW handler is not the player — the activity that plays and answers instead
        private val PLAYER_ACTIVITY = mapOf(
            "org.videolan.vlc" to "org.videolan.vlc.gui.video.VideoPlayerActivity",
            "org.videolan.vlc.debug" to "org.videolan.vlc.gui.video.VideoPlayerActivity",
        )

        // site: an http(s) URL's host and port, the scheme's default port left out (so http://h and https://h are
        // the same site: a server that moves its page to https keeps the bridge); null — not an http(s) URL
        fun site(url: String): String? {
            val u = try {
                Uri.parse(url)
            } catch (e: Exception) {
                return null
            }
            val scheme = u.scheme?.lowercase()
            if (scheme != "http" && scheme != "https") return null
            val host = u.host?.lowercase()?.takeIf { it.isNotEmpty() } ?: return null
            val port = u.port
            val default = port == -1 || (scheme == "http" && port == 80) || (scheme == "https" && port == 443)
            return if (default) host else "$host:$port"
        }

        fun sameSite(a: String, b: String): Boolean {
            val s = site(a) ?: return false
            return s == site(b)
        }

        private val ID = Regex("^[A-Za-z0-9_-]{6,20}$")

        // youtubeId: the video ID of a YouTube link (watch?v=, youtu.be/, /embed/, /shorts/) or a bare ID
        fun youtubeId(s: String): String? {
            val t = s.trim()
            if (ID.matches(t)) return t
            val u = Uri.parse(t)
            val host = u.host?.lowercase() ?: return null
            if (host != "youtu.be" && host != "youtube.com" && !host.endsWith(".youtube.com")) return null
            val seg = u.pathSegments ?: emptyList()
            val id = when {
                host == "youtu.be" -> seg.firstOrNull()
                seg.size >= 2 && (seg[0] == "embed" || seg[0] == "shorts" || seg[0] == "v" || seg[0] == "live") -> seg[1]
                else -> try {
                    u.getQueryParameter("v")
                } catch (e: Exception) {
                    null
                }
            }
            return id?.takeIf { ID.matches(it) }
        }
    }
}
