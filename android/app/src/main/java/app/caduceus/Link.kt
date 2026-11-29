package app.caduceus

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import kotlin.concurrent.thread

class LinkException(message: String, val code: Int = 0) : Exception(message)

data class LinkState(val state: String = "stopped", val detail: String = "") {
    val online get() = state == "online"
}

data class PairingInfo(val paired: Boolean, val pc: String, val relay: String, val deviceId: String, val name: String)

/**
 * Kotlin face of the link code. Every function here turns into one JSON request for the native
 * library; nothing in this file touches the network itself.
 */
object Link {
    val state = MutableStateFlow(LinkState())

    /** Hermes events, exactly as the gateway sent them. */
    val events = MutableSharedFlow<JSONObject>(extraBufferCapacity = 16384, onBufferOverflow = BufferOverflow.DROP_OLDEST)

    /** What the hands-free listener and the live speech channel report: "t" is "voice" or "speech". */
    val voice = MutableSharedFlow<JSONObject>(extraBufferCapacity = 1024, onBufferOverflow = BufferOverflow.DROP_OLDEST)

    @Volatile
    private var pump: Thread? = null

    // Speech pieces must reach Hermes in the order they were written, so they go through one lane.
    private val speechLane = Dispatchers.IO.limitedParallelism(1)
    private val speechScope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + speechLane)

    private fun request(req: JSONObject): Any? {
        val answer = JSONObject(String(Native.call(req.toString().toByteArray(Charsets.UTF_8)), Charsets.UTF_8))
        if (!answer.optBoolean("ok")) {
            throw LinkException(answer.str("error", "request failed"), answer.optInt("code"))
        }
        return answer.opt("result")
    }

    private suspend fun ask(req: JSONObject): Any? = withContext(Dispatchers.IO) { request(req) }

    private fun info(o: Any?): PairingInfo {
        val j = o as? JSONObject ?: JSONObject()
        return PairingInfo(j.optBoolean("paired"), j.str("pc"), j.str("relay"), j.str("device_id"), j.str("name"))
    }

    /** Must be called once before anything else. Starts the thread that collects events. */
    fun init(context: Context): PairingInfo {
        val dir = File(context.filesDir, "link").apply { mkdirs() }
        val result = request(JSONObject().put("op", "init").put("dir", dir.absolutePath))
        if (pump == null) {
            pump = thread(isDaemon = true, name = "link-events") {
                while (true) {
                    val raw = try {
                        Native.nextEvent(30_000)
                    } catch (e: Throwable) {
                        Thread.sleep(1000)
                        null
                    }
                    if (raw == null) continue
                    try {
                        val e = JSONObject(String(raw, Charsets.UTF_8))
                        when (e.str("t")) {
                            "state" -> state.value = LinkState(e.str("state"), e.str("detail"))
                            "event" -> e.optJSONObject("e")?.let { events.tryEmit(it) }
                            "voice", "speech", "wake" -> voice.tryEmit(e)
                        }
                    } catch (_: Exception) {
                    }
                }
            }
        }
        return info(result)
    }

    suspend fun info(): PairingInfo = info(ask(JSONObject().put("op", "info")))

    /** Checks a scanned code without using it. Returns the PC name and the relay address. */
    suspend fun describeCode(code: String): Pair<String, String> {
        val j = ask(JSONObject().put("op", "describe_code").put("code", code)) as JSONObject
        return j.str("pc") to j.str("relay")
    }

    suspend fun pair(code: String, deviceName: String): PairingInfo =
        info(ask(JSONObject().put("op", "pair").put("code", code).put("name", deviceName)))

    suspend fun forget() {
        ask(JSONObject().put("op", "forget"))
    }

    suspend fun start() {
        ask(JSONObject().put("op", "start"))
    }

    suspend fun stop() {
        ask(JSONObject().put("op", "stop"))
    }

    suspend fun reconnect() {
        ask(JSONObject().put("op", "reconnect"))
    }

    /** One request to Hermes. Returns its answer, or throws [LinkException] with Hermes's own reason. */
    suspend fun call(method: String, params: JSONObject = JSONObject(), timeoutSeconds: Int = 60): JSONObject {
        val r = ask(JSONObject().put("op", "call").put("method", method).put("params", params).put("timeout", timeoutSeconds))
        return r as? JSONObject ?: JSONObject()
    }

    /** Downloads a file from the PC into [dest]. Returns the content type. */
    suspend fun getFile(path: String, dest: File): String {
        val j = ask(JSONObject().put("op", "get_file").put("path", path).put("dest", dest.absolutePath)) as JSONObject
        return j.str("content_type")
    }

    /** Sends a picture to a session. Returns Hermes's description of it, with "path" and "mime". */
    suspend fun attach(sessionId: String, file: File): JSONObject =
        ask(JSONObject().put("op", "attach").put("session_id", sessionId).put("file", file.absolutePath).put("name", file.name)) as JSONObject

    /**
     * Sends a file that is not a picture to a session. Hermes answers with "ref_text", the words
     * that point to the file and go into the message, and "path", where the file lies on the PC.
     */
    suspend fun attachFile(sessionId: String, file: File, name: String, mime: String, profile: String): JSONObject =
        ask(
            JSONObject().put("op", "attach_file").put("session_id", sessionId).put("file", file.absolutePath)
                .put("name", name).put("mime", mime).put("profile", profile),
        ) as JSONObject

    /** Asks the PC to delete files sent to Hermes earlier, by the paths Hermes gave for them. */
    suspend fun forgetFiles(paths: List<String>) {
        ask(JSONObject().put("op", "forget_files").put("paths", org.json.JSONArray(paths)))
    }

    /** How Hermes speaks and listens: its speech service, the voice it uses there, and the language it expects to hear ("" = it finds out). */
    suspend fun voice(): Triple<String, String, String> {
        val j = ask(JSONObject().put("op", "voice_get")) as? JSONObject ?: JSONObject()
        return Triple(j.str("provider"), j.str("voice"), j.str("language"))
    }

    /** Tells Hermes which language it will hear in voice messages; "" lets it find out by itself. A setting of Hermes on the PC. */
    suspend fun setSpeechLanguage(code: String) {
        ask(JSONObject().put("op", "speech_language_set").put("text", code))
    }

    /** Changes the voice Hermes speaks with. This is a setting of Hermes on the PC. */
    suspend fun setVoice(name: String) {
        ask(JSONObject().put("op", "voice_set").put("text", name))
    }

    // ---- live speech and hands-free listening ----

    private fun lane(req: JSONObject) {
        speechScope.launch { runCatching { request(req) } }
    }

    /** Opens the live speech channel for one answer. */
    /** Tells the link which languages the phone's own voice speaks, so it knows when the phone can step in. */
    fun phoneVoices(languages: List<String>) = lane(JSONObject().put("op", "phone_voices").put("text", languages.joinToString(",")))

    /**
     * Who speaks the answers. [onPhone]: the phone's own voice reads everything. Otherwise the voice
     * made on the PC reads what it can, and the phone the rest. [online]: the user allowed Hermes's
     * voice, which by default is a service on the internet, for what the PC has no voice for.
     */
    fun speakMode(onPhone: Boolean, online: Boolean) = lane(JSONObject().put("op", "speak_mode").put("on", onPhone).put("online", online))

    /** Whether the PC has a voice of its own switched on, and the languages it reads. */
    suspend fun localVoice(): Pair<Boolean, List<String>> {
        val j = ask(JSONObject().put("op", "local_voice")) as? JSONObject ?: JSONObject()
        return j.optBoolean("on") to j.str("languages").split(",").filter { it.isNotBlank() }
    }

    /** Sends a whole conversation to the model alone. The answer comes as the same events as an answer of Hermes. */
    fun rawChat(session: String, run: String, effort: String, messages: JSONArray) =
        lane(JSONObject().put("op", "raw_chat").put("session_id", session).put("code", run).put("text", effort).put("params", messages))

    fun rawStop(session: String) = lane(JSONObject().put("op", "raw_stop").put("session_id", session))

    /** Asks the PC to load the language model now. The answer comes as "wake" events. */
    fun wake() = lane(JSONObject().put("op", "wake"))

    fun speakStart() = lane(JSONObject().put("op", "speak_start"))

    /** Adds words to the answer being spoken. */
    fun speakText(text: String) {
        if (text.isNotEmpty()) lane(JSONObject().put("op", "speak_text").put("text", text))
    }

    /** The answer is complete; what is left is spoken to the end. */
    fun speakDone() = lane(JSONObject().put("op", "speak_done"))

    /** Silence, at once. */
    fun speakStop() = lane(JSONObject().put("op", "speak_stop"))

    /** [tuning] holds further options for the listener, such as whether the microphone removes echo itself. */
    fun listenStart(turnGapMs: Int, tuning: JSONObject? = null) {
        val req = JSONObject().put("op", "listen_start").put("turn_gap_ms", turnGapMs)
        tuning?.keys()?.forEach { req.put(it, tuning.get(it)) }
        lane(req)
    }

    fun listenStop() = lane(JSONObject().put("op", "listen_stop"))

    /** Tells the listener that the phone itself is making sound, so it is not fooled by its own voice. */
    fun listenLoud(on: Boolean, keep: Boolean = false) = lane(JSONObject().put("op", "listen_loud").put("on", on).put("keep", keep))

    suspend fun transcribe(file: File, mime: String): String =
        (ask(JSONObject().put("op", "transcribe").put("file", file.absolutePath).put("mime", mime)) as JSONObject).str("text")

    /** Has the PC read [text] aloud. Returns the audio file. */
    suspend fun speak(text: String, destBase: File): File =
        File((ask(JSONObject().put("op", "speak").put("text", text).put("dest", destBase.absolutePath)) as JSONObject).getString("file"))
}

/** Text of a field, where a missing field and an explicit JSON null both count as empty. */
fun JSONObject.str(name: String, fallback: String = ""): String = if (isNull(name)) fallback else optString(name, fallback)
