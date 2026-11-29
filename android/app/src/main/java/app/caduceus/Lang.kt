package app.caduceus

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject
import java.util.Locale

/**
 * The language of the app's own words.
 *
 * The words are written in English in the code, wrapped in [tr]. A translation is one file,
 * assets/lang/CODE.json, that maps each English phrase to the phrase in that language, plus
 * "_name" with the language's own name. A phrase missing from the file is shown in English.
 * Adding a language means adding one such file; nothing else has to change.
 *
 * Android's own string resources are not used because the language can be chosen in the app,
 * also on phones that only offer that choice system-wide, and because the same words are needed
 * outside of screens, in notifications.
 */
object Lang {
    /** The user's choice: a language code, or "" to follow the phone. */
    var choice by mutableStateOf("")
        private set

    /** The language in effect. Screens that read it are redrawn when the language changes. */
    var code by mutableStateOf("en")
        private set

    /** The languages that can be chosen: the code and the language's own name. */
    var available: List<Pair<String, String>> = listOf("en" to "English")
        private set

    @Volatile
    private var words: Map<String, String> = emptyMap()

    /** For dates and numbers. */
    val locale: Locale get() = Locale.forLanguageTag(code)

    private fun prefs(context: Context) = context.getSharedPreferences("settings", Context.MODE_PRIVATE)

    private fun read(context: Context, code: String): JSONObject =
        JSONObject(context.assets.open("lang/$code.json").bufferedReader(Charsets.UTF_8).use { it.readText() })

    /** Finds the translations that come with the app and puts the chosen language into effect. */
    fun load(context: Context) {
        val app = context.applicationContext
        val found = mutableListOf("en" to "English")
        for (file in app.assets.list("lang").orEmpty().sorted()) {
            if (!file.endsWith(".json")) continue
            val c = file.removeSuffix(".json")
            found += c to runCatching { read(app, c).optString("_name", c) }.getOrDefault(c)
        }
        available = found
        choice = prefs(app).getString("language", "") ?: ""
        apply(app)
    }

    fun choose(context: Context, code: String) {
        val app = context.applicationContext
        choice = code
        prefs(app).edit().putString("language", code).apply()
        apply(app)
    }

    private fun apply(app: Context) {
        val phone = app.resources.configuration.locales[0].language
        val wanted = choice.ifEmpty { phone }
        val use = if (available.any { it.first == wanted }) wanted else "en"
        words = if (use == "en") {
            emptyMap()
        } else {
            runCatching {
                val j = read(app, use)
                j.keys().asSequence().filter { !it.startsWith("_") }.associateWith { j.getString(it) }
            }.getOrDefault(emptyMap())
        }
        code = use // last, so that screens redrawn by it already find the new words
    }

    internal fun word(text: String): String {
        code // read on purpose: this is what ties a screen to the language
        return words[text] ?: text
    }
}

/**
 * The phrase in the language of the app. [text] is the English phrase; [args] fill its %s and %d.
 */
fun tr(text: String, vararg args: Any?): String {
    val s = Lang.word(text)
    if (args.isEmpty()) return s
    return runCatching { String.format(Lang.locale, s, *args) }.getOrElse { runCatching { String.format(text, *args) }.getOrDefault(text) }
}

/** How long ago, in a few words. */
fun ago(ms: Long): String {
    val minutes = (System.currentTimeMillis() - ms) / 60000
    return when {
        minutes < 1 -> tr("just now")
        minutes < 60 -> tr("%d min ago", minutes)
        minutes < 24 * 60 -> tr("%d h ago", minutes / 60)
        minutes < 7 * 24 * 60 -> tr("%d d ago", minutes / (24 * 60))
        else -> java.text.SimpleDateFormat("d MMM yyyy", Lang.locale).format(java.util.Date(ms))
    }
}
