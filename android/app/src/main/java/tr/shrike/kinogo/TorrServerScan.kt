package tr.shrike.kinogo

import java.net.HttpURLConnection
import java.net.Inet4Address
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.net.Socket
import java.net.URL
import java.security.cert.X509Certificate
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManager
import javax.net.ssl.X509TrustManager
import java.util.concurrent.Callable
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/**
 * Finds TorrServers next to the box: the box itself (127.0.0.1) and every address of its home networks (/24 of each
 * private IPv4 it has), on TorrServer's ports: http 8090 (its default), https 8091 (--ssl, a self-signed certificate)
 * and plain http on 8091. A TorrServer answers /echo with its version (MatriX.151), or 401 when it runs with a login.
 * Takes a couple of seconds; call it off the UI thread.
 */
object TorrServerScan {
    data class Found(val url: String, val version: String, val login: Boolean)

    private val PORTS = listOf("http" to 8090, "https" to 8091, "http" to 8091)

    // a home TorrServer's https has its own self-signed certificate: nothing to check it against (this probe only)
    private val trustAll: SSLContext = SSLContext.getInstance("TLS").apply {
        init(null, arrayOf<TrustManager>(object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<X509Certificate>, authType: String) {}
            override fun checkServerTrusted(chain: Array<X509Certificate>, authType: String) {}
            override fun getAcceptedIssuers(): Array<X509Certificate> = arrayOf()
        }), null)
    }

    fun scan(): List<Found> {
        val hosts = LinkedHashSet<String>()
        hosts.add("127.0.0.1")
        for (net in NetworkInterface.getNetworkInterfaces().toList()) {
            if (!net.isUp || net.isLoopback) continue
            for (addr in net.inetAddresses.toList()) {
                if (addr !is Inet4Address || !addr.isSiteLocalAddress) continue
                val b = addr.address
                val prefix = "${b[0].toInt() and 255}.${b[1].toInt() and 255}.${b[2].toInt() and 255}."
                for (i in 1..254) hosts.add(prefix + i)
            }
        }
        val pool = Executors.newFixedThreadPool(64)
        try {
            val jobs = hosts.map { host -> pool.submit(Callable { probeHost(host) }) }
            return jobs.flatMap { job ->
                try {
                    job.get(8, TimeUnit.SECONDS)
                } catch (e: Exception) {
                    emptyList()
                }
            }
        } finally {
            pool.shutdownNow()
        }
    }

    private fun probeHost(host: String): List<Found> {
        val open = HashMap<Int, Boolean>()
        val out = ArrayList<Found>()
        for ((scheme, port) in PORTS) {
            // a quick connect first: most addresses are empty
            val isOpen = open.getOrPut(port) {
                try {
                    Socket().use { it.connect(InetSocketAddress(host, port), 300) }
                    true
                } catch (e: Exception) {
                    false
                }
            }
            if (!isOpen) continue
            val f = probe("$scheme://$host:$port") ?: continue
            out.add(f)
            if (port == 8091) break // found on 8091: plain http on the same port is moot
        }
        return out
    }

    private fun probe(url: String): Found? {
        return try {
            val c = URL("$url/echo").openConnection() as HttpURLConnection
            if (c is HttpsURLConnection) {
                c.sslSocketFactory = trustAll.socketFactory
                c.setHostnameVerifier { _, _ -> true }
            }
            c.connectTimeout = 800
            c.readTimeout = 1500
            val code = c.responseCode
            when (code) {
                401 -> Found(url, "", true)
                200 -> {
                    val body = c.inputStream.bufferedReader().use { it.readText().take(64).trim() }
                    // not some other web server: TorrServer's echo is a short version string, not a page
                    if (body.isEmpty() || body.startsWith("<")) null else Found(url, body, false)
                }
                else -> null
            }.also { c.disconnect() }
        } catch (e: Exception) {
            null
        }
    }
}
