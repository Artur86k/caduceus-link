package app.caduceus

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/**
 * Looking for a newer version of the app.
 *
 * The app is published on GitHub, and GitHub can be asked for the newest release without an
 * account. That is done only when the user taps "Check for updates": the app never looks by
 * itself. The request says nothing about the phone or its user beyond what any request to a web
 * server says. The app does not install anything either: it shows what it found and hands the
 * address of the new version to the browser, which downloads it.
 */
object Updates {
    private const val HOME = "https://github.com/Artur86k/caduceus-link/"
    private const val NEWEST = "https://api.github.com/repos/Artur86k/caduceus-link/releases/latest"

    /** A published version: its number, the page that describes it, and the app's file, if the release has one. */
    class Release(val version: String, val page: String, val apk: String?)

    /** Asks GitHub for the newest release. Throws with words for the user when that fails. */
    suspend fun newest(): Release = withContext(Dispatchers.IO) {
        val c = try {
            URL(NEWEST).openConnection() as HttpURLConnection
        } catch (e: Exception) {
            throw IOException(tr("GitHub could not be reached"))
        }
        c.connectTimeout = 10_000
        c.readTimeout = 15_000
        c.setRequestProperty("Accept", "application/vnd.github+json")
        c.setRequestProperty("User-Agent", "caduceus-link")
        try {
            val code = try {
                c.responseCode
            } catch (e: Exception) {
                throw IOException(tr("GitHub could not be reached"))
            }
            if (code != 200) throw IOException(tr("GitHub answered %s", code.toString()))
            val text = c.inputStream.use { input ->
                val out = java.io.ByteArrayOutputStream()
                val buf = ByteArray(16384)
                while (out.size() < 2_000_000) {
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                }
                out.toString("UTF-8")
            }
            read(JSONObject(text)) ?: throw IOException(tr("GitHub answered %s", "?"))
        } catch (e: org.json.JSONException) {
            throw IOException(tr("GitHub answered %s", "?"))
        } finally {
            c.disconnect()
        }
    }

    /**
     * Takes the version out of GitHub's answer. Addresses are used only when they lie in the
     * app's own place on GitHub: nothing else is ever handed to the browser.
     */
    fun read(j: JSONObject): Release? {
        val version = j.str("tag_name").trim().removePrefix("v")
        if (!Regex("\\d+(\\.\\d+){1,3}").matches(version)) return null
        val page = j.str("html_url").takeIf { it.startsWith(HOME + "releases/") } ?: (HOME + "releases/latest")
        var apk: String? = null
        val assets = j.optJSONArray("assets")
        if (assets != null) {
            for (i in 0 until assets.length()) {
                val a = assets.optJSONObject(i) ?: continue
                val address = a.str("browser_download_url")
                if (a.str("name").endsWith(".apk") && address.startsWith(HOME + "releases/download/")) {
                    apk = address
                    break
                }
            }
        }
        return Release(version, page, apk)
    }

    /** Whether version [found] is later than version [mine]: "0.1.10" is later than "0.1.9". */
    fun newer(found: String, mine: String): Boolean {
        val a = found.split('.').map { it.toIntOrNull() ?: 0 }
        val b = mine.split('.').map { it.toIntOrNull() ?: 0 }
        for (i in 0 until maxOf(a.size, b.size)) {
            val x = a.getOrElse(i) { 0 }
            val y = b.getOrElse(i) { 0 }
            if (x != y) return x > y
        }
        return false
    }
}

/** What is known about a newer version. */
sealed interface UpdateState {
    /** Nobody has looked yet. */
    data object Unknown : UpdateState

    data object Checking : UpdateState

    /** The app is the newest version there is. */
    data object Newest : UpdateState

    class Newer(val release: Updates.Release) : UpdateState

    class Failed(val why: String) : UpdateState
}
