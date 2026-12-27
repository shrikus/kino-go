package tr.shrike.kinogo

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Handler
import android.os.Looper

/**
 * Tells the TorrServe app of a TorrServer somewhere else (a rented one): TorrServe takes no address from another app, but
 * its search for servers reads what is announced on the home network (DNS-SD, _torrserver._tcp) with a ready address in
 * "url" (MatriX.144 and later). The address has the viewer's key in it, so it is announced only while they are there: till
 * they come back to KinoGo, five minutes at most. UI thread only.
 */
class TorrServerShare(private val context: Context) {
    private val nsd by lazy { context.getSystemService(Context.NSD_SERVICE) as? NsdManager }
    private val main = Handler(Looper.getMainLooper())
    private var on: NsdManager.RegistrationListener? = null
    private val end = Runnable { stop() }

    fun start(name: String, url: String): Boolean {
        stop()
        val info = NsdServiceInfo().apply {
            serviceName = name
            serviceType = "_torrserver._tcp"
            port = 443 // not looked at: "url" goes before it
            setAttribute("url", url)
        }
        val l = object : NsdManager.RegistrationListener {
            override fun onServiceRegistered(i: NsdServiceInfo) {}
            override fun onServiceUnregistered(i: NsdServiceInfo) {}
            override fun onRegistrationFailed(i: NsdServiceInfo, code: Int) {
                main.post { if (on === this) on = null }
            }
            override fun onUnregistrationFailed(i: NsdServiceInfo, code: Int) {}
        }
        try {
            (nsd ?: return false).registerService(info, NsdManager.PROTOCOL_DNS_SD, l)
        } catch (e: Exception) {
            return false
        }
        on = l
        main.postDelayed(end, 5 * 60_000L)
        return true
    }

    fun stop() {
        main.removeCallbacks(end)
        val l = on ?: return
        on = null
        try {
            nsd?.unregisterService(l)
        } catch (e: Exception) { // not registered after all
        }
    }
}
