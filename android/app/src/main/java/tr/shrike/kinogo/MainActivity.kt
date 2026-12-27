package tr.shrike.kinogo

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.Toast
import java.net.HttpURLConnection
import java.net.URL

/**
 * KinoGo for TV boxes: the server's web client in a full-screen WebView. The page detects window.AndroidJS (the
 * TV interface) and hands streams to the box's own player through it. The remote's keys go to the page; Back is
 * handed to it directly (window.__kinogoBack); a long Back or the Menu key opens the app's own menu (server address,
 * reload, updates, exit). A release build updates itself from its GitHub releases (Updater).
 *
 * The WebView shows only the configured server's pages: a link to another site (a trailer, IMDb) goes to another
 * app (a browser, YouTube), so the page never leaves the server and AndroidJS never serves a stranger (Bridge also
 * checks the page's address itself).
 */
class MainActivity : Activity() {
    private lateinit var root: FrameLayout // the WebView, the address screen over it
    private lateinit var web: WebView
    private lateinit var start: ServerScreen
    private lateinit var bridge: Bridge
    private lateinit var apks: Apks
    private lateinit var updater: Updater
    private lateinit var torrServe: TorrServe
    private lateinit var share: TorrServerShare
    private var lastBack = 0L
    private var silent = "" // the address that did not answer: opened anyway when asked for again
    private var backDown = false // Back was pressed here (its release is ours)
    private var menuDown = false // the Menu key, likewise

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        hideSystemBars()

        // KinoGo debug: its page can be driven from a computer (chrome://inspect, adb)
        if (BuildConfig.DEBUG) WebView.setWebContentsDebuggingEnabled(true)
        apks = Apks(this)
        updater = Updater(this, apks)
        torrServe = TorrServe(this, apks)
        share = TorrServerShare(this)
        bridge = Bridge(this, { js -> if (alive()) web.evaluateJavascript(js, null) }, { updater.check(true) }, torrServe, share)
        bridge.server = serverUrl()
        web = makeWeb()
        start = ServerScreen(this) { openServer(it) }
        root = FrameLayout(this)
        root.addView(web)
        root.addView(start)
        setContentView(root)
        web.requestFocus(View.FOCUS_DOWN)

        val url = serverUrl()
        // the first start: kinom.net stands in the field and the button has the focus — OK opens it, another is typed over it
        if (url.isEmpty()) askServer(getString(R.string.server_example), retry = true) else web.loadUrl(url)
        web.postDelayed({ if (alive()) updater.auto() }, 5000)
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun makeWeb(): WebView {
        val w = WebView(this)
        w.setBackgroundColor(Color.parseColor("#0e1014"))
        w.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            mediaPlaybackRequiresUserGesture = false
            // the page (https) talks to TorrServers at home addresses (http): the speed test, a device's own one
            mixedContentMode = WebSettings.MIXED_CONTENT_ALWAYS_ALLOW
            userAgentString = "$userAgentString KinoGo/${BuildConfig.VERSION_NAME}"
        }
        w.webChromeClient = WebChromeClient()
        w.webViewClient = Client()
        w.addJavascriptInterface(bridge, "AndroidJS")
        return w
    }

    private inner class Client : WebViewClient() {
        override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
            bridge.page = url ?: ""
        }

        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean =
            route(request.url.toString(), request.isForMainFrame)

        @Deprecated("Android 5-6: the request's form is API 24+")
        override fun shouldOverrideUrlLoading(view: WebView, url: String): Boolean = route(url, true)

        override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
            if (request.isForMainFrame) noServer()
        }

        // Android 5.x calls only this form (the one above is API 23+)
        @Deprecated("Android 5.x: the request's form is API 23+")
        override fun onReceivedError(view: WebView, errorCode: Int, description: String?, failingUrl: String?) {
            if (Build.VERSION.SDK_INT < 23) noServer()
        }

        // the page's renderer died (out of memory, a WebView crash): a new WebView instead of the whole app (API 26+)
        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            if (view === web && alive()) rebuild() else view.destroy()
            return true
        }
    }

    // route: where a navigation goes — the server's own pages stay here; another site, an app link (intent://,
    // market:, vnd.youtube:) — another app; frames load what they like over http(s), nothing else
    private fun route(url: String, mainFrame: Boolean): Boolean {
        val scheme = Uri.parse(url).scheme?.lowercase() ?: return true
        if (!mainFrame) return scheme != "http" && scheme != "https" && scheme != "about" && scheme != "data" && scheme != "blob"
        when (scheme) {
            "http", "https" -> {
                if (Bridge.sameSite(url, serverUrl())) return false
                bridge.openLink(url)
            }
            "about", "javascript" -> return false
            "intent" -> bridge.openIntent(url)
            "file", "content", "data", "blob" -> {}
            else -> bridge.openLink(url)
        }
        return true
    }

    private fun noServer() {
        if (alive()) askServer(wrong = getString(R.string.no_server), retry = true)
    }

    // rebuild: the dead WebView out, a new one in, at the server's page
    private fun rebuild() {
        val old = web
        (old.parent as? ViewGroup)?.removeView(old)
        old.destroy()
        bridge.page = ""
        web = makeWeb()
        root.addView(web, 0)
        if (!start.shown) web.requestFocus(View.FOCUS_DOWN)
        val url = serverUrl()
        if (url.isNotEmpty()) web.loadUrl(url)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) hideSystemBars()
    }

    @Suppress("DEPRECATION")
    private fun hideSystemBars() {
        window.decorView.systemUiVisibility = (View.SYSTEM_UI_FLAG_FULLSCREEN or View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
            or View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY or View.SYSTEM_UI_FLAG_LAYOUT_STABLE
            or View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION or View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN)
    }

    // ---- the server ----

    private fun prefs() = getSharedPreferences("kinogo", Context.MODE_PRIVATE)

    private fun serverUrl(): String = prefs().getString("server", null) ?: BuildConfig.DEFAULT_URL

    // askServer: the address screen, with what went wrong; Back leaves it for the page once there is a server
    private fun askServer(text: String = serverUrl(), wrong: String = "", retry: Boolean = false) {
        if (alive()) start.ask(text, wrong, serverUrl().isNotEmpty(), retry)
    }

    // openServer: the address as typed on the screen
    private fun openServer(typed: String) {
        var url = typed.trimEnd('/')
        val schemed = url.startsWith("http://", true) || url.startsWith("https://", true)
        // no scheme: a name is a site behind https, an address (an IP, a port) a server at home on http
        if (!schemed) {
            val ip = Regex("^[0-9.]+(:\\d+)?(/.*)?$").matches(url) || Regex(":\\d+(/.*)?$").containsMatchIn(url)
            url = (if (ip) "http://" else "https://") + url
        }
        // a bare "http://" (or junk) has no host, and a host without a dot is a slip ("http://http/" from
        // typing over the prefilled "http://"), not a server — ask again; localhost and IPv6 pass
        val host = Uri.parse(url).host.orEmpty()
        val real = host.contains('.') || host.contains(':') || host.equals("localhost", true)
        if (Bridge.site(url) == null || !real || url.any { it.isWhitespace() }) {
            askServer(typed, getString(R.string.server_bad))
            return
        }
        // no scheme typed: the guess first, then the other one — the first where KinoGo answers. None answers: said on
        // the screen; the same address again is opened as it is (a server that hides its /api/health)
        val tries = if (schemed) listOf(url) else listOf(url, otherScheme(url))
        val anyway = typed == silent
        start.checking(typed)
        Thread {
            val found = tries.firstOrNull { answers(it) } ?: if (anyway) tries.first() else null
            runOnUiThread {
                if (!alive()) return@runOnUiThread
                if (found == null) {
                    silent = typed
                    askServer(typed, getString(R.string.server_silent, typed), true)
                    return@runOnUiThread
                }
                silent = ""
                prefs().edit().putString("server", found).apply()
                bridge.server = found
                closeStart()
                web.loadUrl(found)
            }
        }.start()
    }

    private fun closeStart() {
        start.hide()
        web.requestFocus(View.FOCUS_DOWN)
    }

    private fun otherScheme(url: String) =
        if (url.startsWith("https://", true)) "http://" + url.substring(8) else "https://" + url.substring(7)

    // answers: KinoGo is at url (its /api/health answers with its version); off the main thread
    private fun answers(url: String): Boolean = try {
        val c = URL("$url/api/health").openConnection() as HttpURLConnection
        c.connectTimeout = 4000
        c.readTimeout = 4000
        try {
            c.responseCode == 200 && c.inputStream.bufferedReader().use { it.readText().take(4096) }.contains("\"version\"")
        } finally {
            c.disconnect()
        }
    } catch (e: Exception) {
        false
    }

    private fun showMenu() {
        if (!alive()) return
        val items = mutableListOf<Pair<Int, () -> Unit>>(
            R.string.menu_server to { askServer() },
            R.string.menu_reload to { web.reload() },
            R.string.menu_reset_player to {
                getSharedPreferences("kinogo", Context.MODE_PRIVATE).edit().remove("player").apply()
                Toast.makeText(this, R.string.player_reset, Toast.LENGTH_SHORT).show()
            },
        )
        if (updater.enabled()) items += R.string.menu_update to { updater.check(true) }
        items += R.string.menu_exit to { finish() }
        AlertDialog.Builder(this)
            .setTitle("${getString(R.string.app_name)} ${BuildConfig.VERSION_NAME}")
            .setItems(items.map { getString(it.first) }.toTypedArray()) { _, i -> items[i].second() }
            .show()
    }

    // ---- keys ----

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val menu = event.keyCode == KeyEvent.KEYCODE_MENU || event.keyCode == KeyEvent.KEYCODE_TV_CONTENTS_MENU ||
            event.keyCode == KeyEvent.KEYCODE_TV_MEDIA_CONTEXT_MENU
        if (menu) {
            // like Back below: only a press that began here
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) menuDown = true
            if (event.action == KeyEvent.ACTION_UP) {
                if (menuDown && !event.isCanceled) showMenu()
                menuDown = false
            }
            return true
        }
        if (event.keyCode == KeyEvent.KEYCODE_BACK) {
            // only a press that began here: a player app closes on Back's press, and its release would come to us
            // as a second Back. Tracked here, not with startTracking(): the framework's tracking needs the
            // activity's own dispatch, which some TVs never mark the release with — and then Back did nothing.
            if (event.action == KeyEvent.ACTION_DOWN) {
                if (event.repeatCount == 0) backDown = true
                if (event.isLongPress || event.eventTime - event.downTime >= 700) {
                    if (backDown) showMenu()
                    backDown = false
                }
            }
            if (event.action == KeyEvent.ACTION_UP) {
                if (backDown && !event.isCanceled) back()
                backDown = false
            }
            return true
        }
        return super.dispatchKeyEvent(event)
    }

    // Back goes to the page: KinoGo's client takes it directly (window.__kinogoBack answers whether it did
    // something: 1 or 0); another page (2: no such function) — through the WebView's own history. When there is
    // nothing left, two presses close the app.
    private fun back() {
        if (start.shown) {
            if (serverUrl().isEmpty()) leave() else closeStart()
            return
        }
        val js = "(function(){ return window.__kinogoBack ? (window.__kinogoBack() ? 1 : 0) : 2 })()"
        web.evaluateJavascript(js) { r ->
            if (!alive()) return@evaluateJavascript
            when {
                r == "1" -> {}
                r != "0" && web.canGoBack() -> web.goBack()
                else -> leave()
            }
        }
    }

    private fun leave() {
        val now = System.currentTimeMillis()
        if (now - lastBack < 2000) {
            finish()
            return
        }
        lastBack = now
        Toast.makeText(this, R.string.press_again, Toast.LENGTH_SHORT).show()
    }

    override fun onResume() {
        super.onResume()
        web.onResume()
        share.stop() // back from TorrServe: it has the address, or does not want it
        // back from a player app: the page takes the keys again (some boxes leave the WebView without the focus,
        // and then only Back, which this activity handles itself, would work)
        if (!start.shown) web.requestFocus(View.FOCUS_DOWN)
        apks.resumed()
        bridge.resumed()
    }

    // a player app closed (Bridge opened it for a result): the page hears where it stopped
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == Bridge.REQ_PLAYER) bridge.playerDone(resultCode, data)
    }

    override fun onStart() {
        super.onStart()
        apks.started()
    }

    override fun onStop() {
        apks.stopped()
        super.onStop()
    }

    override fun onPause() {
        backDown = false
        menuDown = false
        apks.paused()
        web.onPause()
        super.onPause()
    }

    override fun onDestroy() {
        share.stop()
        bridge.page = ""
        web.destroy()
        super.onDestroy()
    }
}

// alive: the activity can still show dialogs and run the page (not finishing, not destroyed)
fun Activity.alive() = !isFinishing && !isDestroyed
