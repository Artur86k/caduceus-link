package app.caduceus

import android.app.Application
import androidx.compose.runtime.mutableStateMapOf
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.media.MediaPlayer
import android.media.MediaRecorder
import android.net.ConnectivityManager
import android.net.Network
import android.net.Uri
import android.os.Build
import android.os.SystemClock
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.net.URLEncoder
import java.util.UUID

// ---- what the chat screen shows ----

sealed interface Item {
    val key: String
}

data class UserItem(
    override val key: String,
    val text: String,
    val images: List<File> = emptyList(),
    val voice: Boolean = false,
    /** Paths on the PC of pictures sent earlier, found in a reopened chat. Fetched on demand. */
    val remote: List<String> = emptyList(),
    val imagesFetched: Boolean = remote.isEmpty(),
    /** When it was sent, in milliseconds since 1970. Zero when unknown. */
    val at: Long = System.currentTimeMillis(),
    /** Files sent with the message that are not pictures. */
    val files: List<SentFile> = emptyList(),
) : Item

/** A file that went with a message: its name and, when the phone still knows it, its size in bytes. */
data class SentFile(val name: String, val size: Long = 0)

/** A file picked for the next message: a copy inside the app, under the name it had. */
data class PendingFile(val file: File, val name: String, val size: Long, val mime: String)

data class AssistantItem(
    override val key: String,
    val text: String,
    val thinking: String = "",
    val streaming: Boolean = false,
    val pictures: List<File> = emptyList(),
    val audio: List<File> = emptyList(),
    val files: List<String> = emptyList(),
    /** Videos Hermes made: shown by their first picture, played when tapped. */
    val videos: List<File> = emptyList(),
    /** Files Hermes made that the chat cannot show. They stay on the PC until the user saves one. */
    val downloads: List<RemoteFile> = emptyList(),
    /** Pages Hermes made, such as charts: shown inside the chat. */
    val pages: List<File> = emptyList(),
    val at: Long = System.currentTimeMillis(),
    /** Time from the question to this text, in milliseconds. */
    val took: Long? = null,
    /** How fast the model wrote this answer, in tokens a second. Null when that is not known. */
    val rate: Double? = null,
) : Item

data class ToolItem(
    override val key: String,
    val name: String,
    val done: Boolean,
    val at: Long = System.currentTimeMillis(),
    /** How long the step ran, in milliseconds. */
    val took: Long? = null,
    /** Hermes's own name for this call, to find the step again when it ends. */
    val id: String = "",
    /** What the step was given: the command, the query, the address. Empty when Hermes did not say. */
    val input: String = "",
    /** What came back. Empty while the step runs, and when Hermes did not say. */
    val output: String = "",
) : Item

/** The most text of a step that is kept, in characters. A web page or a long listing is cut there. */
private const val STEP_TEXT = 8000

private fun stepText(text: String): String =
    if (text.length <= STEP_TEXT) text else text.take(STEP_TEXT) + "\n" + tr("… cut here: %d characters in all", text.length)

/** What a step was given, as text to read and to copy: the command, the code, the query, the addresses, or all of it. */
fun toolInput(args: JSONObject?): String {
    if (args == null || args.length() == 0) return ""
    for (k in listOf("command", "code", "query")) (args.opt(k) as? String)?.takeIf { it.isNotBlank() }?.let { return stepText(it) }
    args.optJSONArray("urls")?.let { a -> return stepText((0 until a.length()).joinToString("\n") { a.optString(it) }) }
    if (args.length() == 1) (args.opt(args.keys().next()) as? String)?.let { return stepText(it) }
    return stepText(runCatching { args.toString(2) }.getOrDefault(args.toString()).replace("\\/", "/"))
}

/** What came back from a step, as text to read and to copy. */
fun toolOutput(result: Any?): String {
    var r = result
    if (r is String) {
        var t = r.trim()
        // Hermes wraps what came from outside in a warning for the model. The reader needs what is inside.
        if (t.startsWith("<untrusted_tool_result")) {
            t = t.substringAfter('>').substringBeforeLast("</untrusted_tool_result>").trim()
            if (t.startsWith("The following content was retrieved")) t = t.substringAfter("\n\n", "").trim()
        }
        r = (if (t.startsWith("{")) runCatching { JSONObject(t) }.getOrNull() else null) ?: return stepText(t)
    }
    if (r is JSONObject) {
        val said = r.opt("output")
        if (said is String) {
            val code = r.optInt("exit_code", 0)
            val error = (r.opt("error") as? String).orEmpty()
            return stepText(listOf(said.trimEnd(), if (code != 0) "[exit code $code]" else "", error).filter { it.isNotBlank() }.joinToString("\n"))
        }
        return stepText(runCatching { r.toString(2) }.getOrDefault(r.toString()).replace("\\/", "/"))
    }
    return if (r == null || r == JSONObject.NULL) "" else stepText(r.toString())
}

data class ApprovalItem(
    override val key: String,
    val promptId: String,
    val generation: Long?,
    val title: String,
    val detail: String,
    val choices: List<String> = listOf("once", "deny"),
    val answer: String? = null,
) : Item

data class QuestionItem(
    override val key: String,
    val promptId: String,
    val generation: Long?,
    val question: String,
    val choices: List<String> = emptyList(),
    val multi: Boolean = false,
    val selected: Set<Int> = emptySet(),
    val sending: Boolean = false,
    val answered: Boolean = false,
) : Item

/** A line from the app itself. A quiet one tells of something ordinary and is not shown as an error. */
data class NoticeItem(override val key: String, val text: String, val quiet: Boolean = false) : Item

/**
 * The three kinds of chat. Hermes as it is; Hermes from a second, empty profile, with its tools
 * but without its notes about the user and without learned skills; and the language model alone,
 * with nothing of Hermes around it.
 */
enum class ChatKind { Hermes, Clean, Raw }

/**
 * One model Hermes can run a chat on. [provider] is Hermes's own name for the place the model
 * runs at, and [providerName] is the name to show. [local] says whether that place is the PC or
 * the network at home; it is null when the app cannot tell.
 */
data class ModelChoice(val model: String, val provider: String, val providerName: String, val local: Boolean?)

/** One line of the setup check: what was looked at, how it stands ("ok", "warn", "fail"), and what to do. */
data class SetupLine(val id: String, val title: String, val state: String, val detail: String, val fix: String)

/** Whether a web address points at the PC itself or at the network at home. */
private fun localAddress(url: String): Boolean {
    val host = runCatching { java.net.URI(url.trim()).host }.getOrNull()?.lowercase()?.trim('[', ']') ?: return false
    if (host == "localhost" || host.endsWith(".localhost") || host.endsWith(".local") || host == "::1") return true
    val parts = host.split('.')
    val n = parts.mapNotNull { it.toIntOrNull() }
    if (parts.size != 4 || n.size != 4) return false
    return n[0] == 127 || n[0] == 10 || (n[0] == 192 && n[1] == 168) || (n[0] == 172 && n[1] in 16..31) || (n[0] == 169 && n[1] == 254)
}

data class SessionRow(
    val id: String,
    val title: String,
    val preview: String,
    val lastActive: Double,
    val messages: Int,
    val running: Boolean,
    val kind: ChatKind = ChatKind.Hermes,
    val profile: String = "",
    val unread: Boolean = false,
) {
    val group: String get() = if (kind == ChatKind.Raw) PHONE_GROUP else profile
    val key: String get() = if (profile.isEmpty()) id else "$profile:$id"
}

private val MEDIA_LINE = Regex("(?m)^[ \\t>*-]*MEDIA:\\s*(\\S.*?)\\s*$")
// Hermes desktop shows a page next to the chat for a line like ::preview{file="C:\\charts\\prices.html"}.
// That is how Hermes hands over a chart: a small page that draws it.
private val PREVIEW_LINE = Regex("(?m)^[ \\t>*-]*::preview\\{[^}\\n]*?file\\s*=\\s*\"([^\"\\n]+)\"[^}\\n]*\\}\\s*$")

// A picture written into the text on a line of its own: ![what it shows](where it is)
private val IMAGE_LINE = Regex("(?m)^[ \\t>*-]*!\\[[^\\]\\n]*\\]\\(\\s*<?([^)\\s>]+)>?[^)\\n]*\\)\\s*$")
private val PICTURE = Regex("(?i)\\.(png|jpe?g|webp|gif|bmp)$")
private val PAGE = Regex("(?i)\\.(html?|svg)$")
private val VIDEO = Regex("(?i)\\.(mp4|m4v|webm|mkv|mov|3gp)$")
private val AUDIO = Regex("(?i)\\.(mp3|ogg|opus|wav|m4a|aac|flac)$")

// Hermes keeps a sent file inside the message too: a line "@file:<where>" before the user's
// words, and after them, under a heading, what it read from the file.
private val SENT_FILE = Regex("^@file:(?:`([^`\\n]+)`|\"([^\"\\n]+)\"|'([^'\\n]+)'|(\\S+))[ \\t]*(?:\\n|$)")
private const val ATTACHED_CONTEXT = "--- Attached Context ---"

/** Splits a stored user message into what the user wrote and the names of the files sent with it. */
fun splitSentFiles(content: String): Pair<String, List<String>> {
    var text = content.trimStart()
    val names = ArrayList<String>()
    while (true) {
        val m = SENT_FILE.find(text) ?: break
        val where = m.groupValues.drop(1).first { it.isNotEmpty() }
        names += where.substringAfterLast('/').substringAfterLast('\\')
        text = text.substring(m.range.last + 1).trimStart()
    }
    if (names.isNotEmpty()) {
        val cut = text.indexOf(ATTACHED_CONTEXT)
        if (cut >= 0) text = text.substring(0, cut)
    }
    return text.trim() to names
}

/**
 * The throwaway message sent to a new chat when a conversation starts, and removed again.
 * It must not ask for anything that would spoil later answers if it ever stayed in the chat:
 * an earlier wording, "reply with a single word", once stayed, and Hermes then answered real
 * questions with one word.
 */
const val WARM_UP = "Hello! This is only a microphone check. Just say hi."

/**
 * A chat title or preview as people should see it. Hermes builds these from the stored message,
 * so a chat that began with a photo would otherwise be named after the bracketed description.
 */
fun cleanTitle(raw: String): String {
    val (rest, pictures) = splitSentPictures(raw)
    val (text, files) = splitSentFiles(rest)
    return when {
        // A name cut off in the middle of the place where the file lies says nothing.
        text.isEmpty() && files.isNotEmpty() -> files.first().takeUnless { it.endsWith("...") || it.endsWith("…") } ?: tr("File")
        text.startsWith(WARM_UP) -> "" // the throwaway message that readies a new chat is never a title
        text.startsWith("[The user sent an image~") -> tr("Photo") // cut off before the user's own words
        text.startsWith("@image:") -> tr("Photo")
        text.isEmpty() && pictures.isNotEmpty() -> tr("Photo")
        else -> text
    }
}

/** Text of a reply without the lines that only carry a file path. */
fun withoutMediaLines(text: String): String =
    IMAGE_LINE.replace(PREVIEW_LINE.replace(MEDIA_LINE.replace(text, ""), ""), "").replace(Regex("\\n{3,}"), "\n\n").trim()

/** Every file an answer points at, in the order of the text: paths on the PC, and web addresses of pictures. */
fun mediaPaths(text: String): List<String> =
    listOf(MEDIA_LINE, PREVIEW_LINE, IMAGE_LINE)
        .flatMap { line -> line.findAll(text).map { it.range.first to it.groupValues[1].trim('`', '"', '\'', ' ') } }
        .sortedBy { it.first }.map { it.second }.filter { it.isNotEmpty() }.distinct()

class AppModel(app: Application) : AndroidViewModel(app) {
    private val ctx: Context get() = getApplication()
    private val prefs = app.getSharedPreferences("settings", Context.MODE_PRIVATE)

    // ---- the PCs this phone is paired with ----
    //
    // A phone can be paired with several PCs, each with a Hermes of its own. One of them is in
    // use at a time: its chats are listed, and a new chat begins there. What belongs to one PC,
    // the models it offers, the model picked for new chats and the temporary chats still to be
    // erased, is kept for each PC apart. The settings of the app itself are the same for all.

    /** Every PC this phone is paired with. */
    var pcs by mutableStateOf(Pcs.list(app))
        private set

    /** The PC in use, by its name on this phone. */
    var pcId by mutableStateOf(Pcs.active(app))
        private set

    /** The pairing screen is open to add one more PC. */
    var addingPc by mutableStateOf(false)

    /** The app is going over to another PC. */
    var pcBusy by mutableStateOf(false)
        private set

    /** The name under which a setting is kept for one PC. The first PC keeps the plain names it always had. */
    private fun own(name: String, pc: String = pcId) = if (pc.isEmpty()) name else "$name@$pc"

    var pairing by mutableStateOf(PairingInfo(false, "", "", "", ""))
        private set
    var pairBusy by mutableStateOf(false)
        private set
    var pairError by mutableStateOf<String?>(null)

    val items = mutableStateListOf<Item>()
    val pendingQuestion: QuestionItem?
        get() = items.firstOrNull { it is QuestionItem && !it.answered } as? QuestionItem
    var sessionId by mutableStateOf<String?>(null)
        private set
    var title by mutableStateOf("")
        private set
    var busy by mutableStateOf(false)
        private set
    var loading by mutableStateOf(false)
        private set

    var sessions by mutableStateOf<List<SessionRow>>(emptyList())
        private set
    var sessionsLoading by mutableStateOf(false)
        private set
    var sessionsError by mutableStateOf<String?>(null)
        private set

    val pendingImages = mutableStateListOf<File>()

    /** Files picked for the next message that are not pictures. */
    val pendingFiles = mutableStateListOf<PendingFile>()
    var recording by mutableStateOf(false)
        private set
    var transcribing by mutableStateOf(false)
        private set
    var speakingKey by mutableStateOf<String?>(null)
        private set
    var message by mutableStateOf<String?>(null) // one-line note shown briefly at the bottom

    var speakReplies by mutableStateOf(prefs.getBoolean("speak_replies", false))
        private set
    var autoApprove by mutableStateOf(prefs.getBoolean("auto_approve", false))
        private set
    var showTimes by mutableStateOf(prefs.getBoolean("timestamps", false))
        private set

    /** After an answer, the model on the PC is asked for messages the user might send next. */
    var suggest by mutableStateOf(prefs.getBoolean("suggest", false))
        private set

    /**
     * How hard Hermes thinks in this chat: "" for the level set in Hermes itself, or one of
     * none, low, medium, high. The last choice is remembered and used for new chats.
     */
    var thinking by mutableStateOf(prefs.getString("thinking", "") ?: "")
        private set

    /** When the question being answered was sent. Zero when Hermes is idle. */
    var turnStarted by mutableStateOf(0L)

    // The speed of an answer is the tokens of the model call that wrote it, as the PC counted them,
    // over the time that call spent writing, from its first piece to its end. Waiting for the model,
    // the time tools run and the calls that only asked for a tool are left out: Hermes tells the
    // turn's tokens after every finished call, so what came before the last call can be taken off.
    // Only a turn that was seen from its start is timed.
    private var timed = false
    private var writeFrom = 0L // when the model began to write in the call that is running; 0 while it waits or a tool runs
    private var writeMs = 0L // how long the call that is running has written
    private var turnTokens = -1L // the tokens of this turn so far, from Hermes's "session.usage"; -1 until it says
    private var tokensBefore = 0L // the turn's tokens before the call that is running; -1 when that is not known

    // Hermes keeps the model's thinking to itself unless a viewer asks for it. Thinking that never
    // reached the phone was written before the first piece came in, so its tokens are taken out of
    // the count; the PC says how many they were, as a running total for the chat.
    private var thinkingSeen = -1L // that total as last told; -1 when this chat has not told it yet
    private var thinkingBefore = -1L // the total before the call that is running; -1 when not known
    private var thoughtsCame = false // the call that is running sent its thinking along

    private var lastPieceAt = 0L // when the newest piece of the call that is running came in

    /** Called for every piece the model writes. */
    private fun writingStarts() {
        if (!timed) return
        val now = SystemClock.elapsedRealtime()
        lastPieceAt = now
        if (writeFrom != 0L) return
        if (tokensBefore < 0) { // the first piece after a tool: Hermes has just told the counts
            tokensBefore = turnTokens
            thinkingBefore = thinkingSeen
        }
        writeFrom = now
    }

    /**
     * The model has stopped writing. The time counts up to its last piece: the end of the turn
     * is told a moment later, and for a short answer that moment made the speed look a quarter
     * lower than it was.
     */
    private fun writingStops() {
        if (writeFrom != 0L) writeMs += (if (lastPieceAt > writeFrom) lastPieceAt else SystemClock.elapsedRealtime()) - writeFrom
        writeFrom = 0L
    }
    private var askedAt = 0L // when the last spoken question was sent
    private var soundSince = 0L // when the sound began that the words now arriving were made from
        private set

    // ---- hands-free conversation ----

    /** What the conversation is doing right now. */
    enum class Talk { Listening, Hearing, Thinking, Speaking, Choosing }

    var talkOn by mutableStateOf(false)
        private set
    var talkPhase by mutableStateOf(Talk.Listening)
        private set

    /** The words of the current turn, as far as they have been understood. */
    var talkHeard by mutableStateOf("")
        private set

    /** Loudness of the microphone, 0 to 1. */
    var talkLevel by mutableStateOf(0f)
        private set

    /** Whether speaking interrupts Hermes right now. False on the loudspeaker, where a tap does it. */
    var talkByVoice by mutableStateOf(false)
        private set

    var handsFree by mutableStateOf(prefs.getBoolean("hands_free", true))
        private set
    var voiceInterrupt by mutableStateOf(prefs.getBoolean("voice_interrupt", true))
        private set

    /** Whether conversations use a Bluetooth hands-free connection, such as a car's, when there is one. */
    var btHandsFree by mutableStateOf(prefs.getBoolean("bt_hands_free", true))
        private set

    fun changeBtHandsFree(on: Boolean) {
        btHandsFree = on
        prefs.edit().putBoolean("bt_hands_free", on).apply()
    }

    /** How long a pause must be before Hermes answers, in milliseconds. */
    var turnGap by mutableStateOf(prefs.getInt("turn_gap", 1100))
        private set

    private val audio = VoiceAudio(app).also { a ->
        a.languageHint = { speechLanguage.ifEmpty { Lang.code } }
        a.onPhoneVoices = { can -> phoneVoices = can }
        // Over Bluetooth hands-free the car removes the echo, whatever was found out about the phone itself.
        a.closeMicWhilePhoneSpeaks = { talkOn && !((a.callMode || prefs.getBoolean("echo_clean", false)) && voiceInterrupt) }
        a.wantHandsFree = { btHandsFree }
        a.onDevicesChanged = { followDevices() }
        a.onUnspeakable = {
            // Said once per answer, not once per sentence.
            viewModelScope.launch {
                if (!unspeakableTold) {
                    unspeakableTold = true
                    message = tr("No voice can read this answer aloud: the voice of Hermes does not read this language, and this phone has no voice for it either. Choose another voice in Settings.")
                }
            }
        }
    }
    private var unspeakableTold = false

    /** The languages the phone's own voice speaks; null until the phone has said. */
    @Volatile
    private var phoneVoices: List<String>? = null

    /** Answers are spoken by the phone's own voice instead of Hermes's. */
    var speakOnPhone by mutableStateOf(prefs.getBoolean("speak_on_phone", false))

    fun changeSpeakOnPhone(on: Boolean) {
        speakOnPhone = on
        prefs.edit().putBoolean("speak_on_phone", on).apply()
        applySpeechSettings()
    }

    /**
     * The user allowed a voice from the internet. Off until they turn it on: Hermes speaks through
     * a service on the internet unless it was set up otherwise, and no text is sent there unasked.
     */
    var onlineVoice by mutableStateOf(prefs.getBoolean("online_voice", false))

    fun changeOnlineVoice(on: Boolean) {
        onlineVoice = on
        prefs.edit().putBoolean("online_voice", on).apply()
        applySpeechSettings()
    }

    /** The voice made on the PC: null until the PC has said, then whether it is on and what it reads. */
    var pcVoice by mutableStateOf<Pair<Boolean, List<String>>?>(null)
    var pcSpeakers by mutableStateOf<Map<String,List<String>>>(emptyMap())
        private set
    var pcDefaults by mutableStateOf<Map<String,String>>(emptyMap())
        private set
    private fun savedSpeakers(): Map<String,String> {
        val saved = JSONObject(prefs.getString(own("local_speakers"), "{}") ?: "{}")
        return saved.keys().asSequence().associateWith { saved.optString(it) }
    }
    var speakers by mutableStateOf(savedSpeakers())
        private set

    var synthesisModes by mutableStateOf(false)
        private set
    var voiceLock by mutableStateOf(prefs.getBoolean(own("voice_lock"), false))
        private set

    fun changeVoiceLock(on: Boolean) {
        voiceLock = on
        prefs.edit().putBoolean(own("voice_lock"), on).apply()
        applySpeechSettings()
    }
    var realtimeAvailable by mutableStateOf(false)
        private set
    var realtime by mutableStateOf(prefs.getBoolean(own("realtime"), false))
        private set
    private var realtimeTalk = false
    var fishAvailable by mutableStateOf(false)
        private set
    var fishVoice by mutableStateOf(prefs.getBoolean(own("realtime1"), false))
        private set
    var fishTalk by mutableStateOf(false)
        private set
    private var fishWarm: kotlinx.coroutines.Job? = null

    fun changeFishVoice(on: Boolean) {
        fishVoice = on
        prefs.edit().putBoolean(own("realtime1"), on).apply()
        if (on) changeRealtime(true)
    }

    fun changeRealtime(on: Boolean) {
        realtime = on
        prefs.edit().putBoolean(own("realtime"), on).apply()
        if (on) wakeModel()
    }

    var fastRecognitionAvailable by mutableStateOf(false)
        private set
    var fastRecognition by mutableStateOf(prefs.getBoolean(own("fast_stt"), false))
        private set

    fun changeFastRecognition(on: Boolean) {
        fastRecognition = on
        prefs.edit().putBoolean(own("fast_stt"), on).apply()
    }
    var synthesisMode by mutableStateOf(prefs.getString(own("synthesis_mode"), "balanced") ?: "balanced")
        private set

    fun chooseSynthesisMode(mode: String) {
        if (mode !in listOf("fast", "balanced", "quality")) return
        synthesisMode = mode
        prefs.edit().putString(own("synthesis_mode"), mode).apply()
        applySpeechSettings()
    }

    private fun applySpeechSettings() =
        if (realtimeTalk) Link.speakMode(false, false, speakers, "realtime", true)
        else Link.speakMode(speakOnPhone, onlineVoice, speakers, synthesisMode, voiceLock)

    fun selectSpeaker(lang: String, id: String) {
        if (id.isNotEmpty() && id !in pcSpeakers[lang].orEmpty()) return
        speakers = if (id.isEmpty()) speakers - lang else speakers + (lang to id)
        prefs.edit().putString(own("local_speakers"), JSONObject(speakers).toString()).apply()
        applySpeechSettings()
    }

    suspend fun previewSpeaker(lang: String, id: String, dest: File) {
        val pc = pcId
        val body = JSONObject().put("preview", id).put("text", voiceSample("$lang-")).put("mode", synthesisMode)
        val reply = Link.post("/caduceus/speak", body)
        check(reply.optString("voice") == id)
        val audio = reply.getString("data_url").substringAfter("base64,", "")
        val bytes = android.util.Base64.decode(audio, android.util.Base64.DEFAULT)
        check(bytes.isNotEmpty() && pc == pcId && !talkOn && !busy)
        dest.writeBytes(bytes)
        playClip(dest)
    }
    private var streaming = false // the answer in progress is being spoken as it arrives
    private var streamHeard = false // the live speech channel produced sound for it

    /** A finished answer that the live speech channel has not spoken yet, and may still fail to speak. */
    private var unheard: AssistantItem? = null

    /** The live channel gave up on the answer: read it the plain way, once. */
    private fun readUnheard() {
        val item = unheard ?: return
        unheard = null
        if (!streamHeard && !busy && !audio.isPlaying) {
            vlog("live speech gave no sound: reading the answer the plain way")
            speak(item)
        }
    }
    private var filter = SpeechFilter()
    // Speech was noticed while Hermes talks. The talking is held until it is clear whether a person
    // really cut in, or the microphone only caught the phone's own voice.
    private var deciding = false

    /** The turn being heard began by cutting Hermes off in mid-speech. */
    private var cutIn = false

    /** When the speech was last held to listen. */
    private var heldAt = 0L

    /** How many level reports in a row were loud while the speech was held. */
    private var heldLoud = 0

    /**
     * How many times in a row the answer was held for a sound that turned out to have no words in
     * it: a cough, the phone being moved, a television. After two, the answer is not held for
     * sounds any more; only words stop it. Words from the user set it back to zero.
     */
    private var wordlessHolds = 0

    // ---- waking the model ----
    //
    // The model server on the PC puts the model away after a while, and loading it again takes
    // most of a minute. The app asks for it as soon as it is opened, so that it is usually there
    // by the time the first question has been spoken. If it is not, the phone says so, instead
    // of leaving the user with a long silence.

    /** A request to load the model is on its way and has not been answered. */
    var modelWaking by mutableStateOf(false)
        private set

    /** When that request was sent, by the clock on the wall: the screen shows how long it has been. */
    var wakeStartedAt by mutableStateOf(0L)
        private set
    private var wakeAsked = 0L
    private var wakeFor = ""
    private var wakeTold = false

    /** Asks the PC to load the model the chat on screen needs, unless it was asked for that one a moment ago. */
    fun wakeModel() {
        if (fishTalk || (chatKind == ChatKind.Raw && fishVoice && realtime && !speakOnPhone)) return
        val now = SystemClock.elapsedRealtime()
        if (!pairing.paired || !Link.state.value.online || modelWaking) return
        val shown = shownModel
        if (shown?.local == false) return // the chat on screen runs elsewhere: the model on the PC is not needed
        // The PC is told which model that is. Otherwise it wakes the one Hermes uses by default,
        // and a cloud one needs no waking.
        val direct = chatKind == ChatKind.Raw
        val name = if (direct) directPick else if (shown?.local == true) shown.model else ""
        val target = if (direct) "\u0000direct$name" else name
        if (wakeAsked != 0L && now - wakeAsked < 45_000 && target == wakeFor) return
        wakeAsked = now
        wakeFor = target
        Link.wake(name, direct)
    }

    private fun onWake(e: JSONObject) {
        when (e.str("e")) {
            "start" -> {
                modelWaking = true
                wakeTold = false
                wakeAsked = SystemClock.elapsedRealtime()
                wakeStartedAt = System.currentTimeMillis()
            }
            "done" -> {
                modelWaking = false
                vlog("the model answered the wake-up: ready=${e.optBoolean("ready")} after ${e.optLong("ms")} ms" +
                    (e.str("error").takeIf { it.isNotEmpty() }?.let { " ($it)" } ?: ""))
            }
        }
    }

    /** Called when a spoken question is sent. If the model is still being loaded, the user is told. */
    private fun tellIfModelLoads() {
        if (!modelWaking || wakeTold || SystemClock.elapsedRealtime() - wakeAsked < 2500) return
        wakeTold = true
        audio.announce(tr("One moment. The model is loading."))
    }

    // ---- an answer that was interrupted ----
    //
    // Hermes writes an answer in seconds and the voice needs minutes to say it, so when the user
    // interrupts, Hermes has no idea how far the voice had got. The app does. It keeps what was
    // not said yet: "go on" then reads on from that very word, without asking Hermes again, and
    // anything else the user says reaches Hermes with a note of the last words that were heard.

    // ---- messages the user might send next ----
    //
    // When an answer is complete, the PC is asked for a few short messages the user might send
    // next, and they are offered above the message field. The model that wrote the answer writes
    // them, in a short request of its own that Hermes never sees. Only a model on the PC is asked:
    // for an answer of a cloud model there are no suggestions, and nothing is sent anywhere.
    // The model serves one request at a time, so the request is given up the moment the user
    // sends something.

    /** What is offered for the chat on screen. Empty most of the time. */
    var suggestions by mutableStateOf<List<String>>(emptyList())
        private set
    private var suggestRuns = 0
    private var suggestRun: String? = null // the request that is on its way, by the name it was asked under
    private var stopAsked = false // the user stopped the answer that is being written

    /** Forgets what is offered and gives up a request that is on its way. */
    private fun dropSuggestions() {
        if (suggestRun != null) {
            suggestRun = null
            Link.suggestStop()
        }
        if (suggestions.isNotEmpty()) suggestions = emptyList()
    }

    private fun askSuggestions(answer: AssistantItem) {
        if (!suggest || talkOn || !Background.foreground || !Link.state.value.online) return
        val direct = chatKind == ChatKind.Raw
        val shown = shownModel
        if (!direct && shown?.local != true) return // only a model on the PC is asked
        val asked = items.lastOrNull { it is UserItem } as UserItem? ?: return
        if (asked.voice || asked.text.isBlank()) return // somebody who talks does not tap suggestions
        if (items.any { (it is QuestionItem && !it.answered) || (it is ApprovalItem && it.answer == null) }) return
        val said = withoutMediaLines(answer.text).trim()
        if (said.isEmpty()) return
        val run = "s" + (++suggestRuns)
        suggestRun = run
        Link.suggest(
            run,
            JSONObject().put("model", if (direct) directPick else shown?.model.orEmpty()).put("direct", direct)
                .put("user", asked.text.take(3000))
                // The PC passes on the beginning and the end of a long answer. The middle is not sent at all.
                .put("answer", if (said.length > 8000) said.take(2500) + "\n" + said.takeLast(5000) else said)
                .put("count", 3),
        )
    }

    private fun onSuggest(e: JSONObject) {
        if (e.str("run") != suggestRun) return // an answer to a request that was given up
        suggestRun = null
        if (busy || !suggest) return
        suggestions = strings(e.optJSONArray("list")).map { it.trim() }.filter { it.isNotEmpty() && it.length <= 120 }.take(4)
    }

    // ---- a newer version ----

    /** What the last look for a newer version found. The app looks only when asked to. */
    var update by mutableStateOf<UpdateState>(UpdateState.Unknown)
        private set

    fun checkForUpdates() {
        if (update is UpdateState.Checking) return
        update = UpdateState.Checking
        viewModelScope.launch {
            update = try {
                val found = Updates.newest()
                if (Updates.newer(found.version, BuildInfo.VERSION)) UpdateState.Newer(found) else UpdateState.Newest
            } catch (e: Exception) {
                UpdateState.Failed(e.message ?: e.javaClass.simpleName)
            }
        }
    }

    // ---- words handed to the message field ----

    /**
     * Words that are to appear in the message field: a beginning that was tapped in a new chat,
     * or text another app shared. The chat screen takes them and empties this.
     */
    var draft by mutableStateOf<String?>(null)

    /** A new chat offers a few beginnings of messages to tap. */
    var starters by mutableStateOf(prefs.getBoolean("starters", true))
        private set

    fun changeStarters(on: Boolean) {
        starters = on
        prefs.edit().putBoolean("starters", on).apply()
    }

    /** Counts the new chats begun, so that each can offer other beginnings. */
    var newChats by mutableStateOf(0)
        private set

    /**
     * Takes what another app shared. Text goes into the message field of a new chat, pictures and
     * files wait next to it. Nothing is sent until the user sends it.
     */
    fun takeShared(text: String, files: List<Uri>) {
        if (!pairing.paired) {
            android.widget.Toast.makeText(ctx, tr("Pair this phone with a PC first."), android.widget.Toast.LENGTH_LONG).show()
            return
        }
        if (text.isBlank() && files.isEmpty()) return
        endTalk()
        // A chat that has begun is left alone, and a chat with the model alone takes no files.
        if (busy || items.isNotEmpty() || sessionId != null || (files.isNotEmpty() && chatKind == ChatKind.Raw)) newChat()
        chatRequests++
        if (text.isNotBlank()) draft = text.trim().take(20_000)
        files.take(6).forEach { addFile(it) }
    }

    /** Shows a new chat, as the shortcut on the app's icon asks for. A chat that is still empty stays. */
    fun newChatFromOutside() {
        if (!pairing.paired) return
        endTalk()
        chatRequests++
        if (busy || items.isNotEmpty() || (sessionId != null && sessionId != warmedSession)) newChat()
    }

    /**
     * Starts a hands-free conversation in a new chat. The tile in the phone's quick settings and
     * the shortcut on the app's icon ask for this.
     */
    fun talkFromOutside() {
        if (!pairing.paired || talkOn) return
        chatRequests++
        viewModelScope.launch {
            for (n in 0 until 60) { // right after a start the link needs a moment
                if (Link.state.value.online) break
                kotlinx.coroutines.delay(250)
            }
            if (!Link.state.value.online) {
                message = tr("Waiting for the connection to %s.", pairing.pc.ifEmpty { tr("the PC") })
                return@launch
            }
            if (talkOn) return@launch
            if (busy || items.isNotEmpty() || (sessionId != null && sessionId != warmedSession)) newChat()
            startTalk()
        }
    }

    // ---- chats kept at the top of the list ----

    /** The chats pinned to the top of the list of earlier chats, for the PC in use. The phone alone knows them. */
    var pinned by mutableStateOf(readPins())
        private set

    private fun readPins(): Set<String> = prefs.getStringSet(own("pinned"), emptySet())?.toSet() ?: emptySet()

    fun togglePin(id: String) {
        pinned = if (id in pinned) pinned - id else pinned + id
        prefs.edit().putStringSet(own("pinned"), pinned).apply()
        sessions = ordered(sessions)
    }

    /** Pinned chats first, and within each group the chat used last. */
    private fun ordered(rows: List<SessionRow>) =
        rows.sortedWith(compareByDescending<SessionRow> { it.key in pinned }.thenByDescending { it.lastActive })

    // ---- finding a chat ----
    //
    // The list of earlier chats is searched on the phone, by the name of a chat and by its first
    // message. A chat with the model alone is kept on the phone and is searched in full. Hermes
    // is asked as well, for chats of that name that are too old to be in the list.

    /** Whether a chat in the list has [query] in its name or in its first message. */
    fun chatMatches(row: SessionRow, query: String): Boolean =
        row.title.contains(query, ignoreCase = true) || row.preview.contains(query, ignoreCase = true)

    /** The chats kept on this phone that have [query] anywhere in what was said. */
    suspend fun rawChatsWith(query: String): Set<String> = withContext(Dispatchers.IO) {
        rawFolder().listFiles { f -> f.name.endsWith(".json") }.orEmpty().mapNotNull { f ->
            runCatching {
                val j = JSONObject(f.readText())
                val list = j.optJSONArray("messages") ?: JSONArray()
                val has = (0 until list.length()).any { list.optJSONObject(it)?.str("text").orEmpty().contains(query, ignoreCase = true) }
                if (has) j.str("id") else null
            }.getOrNull()
        }.toSet()
    }

    /** Asks Hermes for the chats with [query] in their name. An old PC program or no connection gives none. */
    suspend fun chatsNamed(query: String): List<SessionRow> = coroutineScope {
        val q = query.trim().take(100)
        if (q.length < 2 || !Link.state.value.online) return@coroutineScope emptyList()
        val pc = pcId
        val temp = tempChats().keys().asSequence().toSet()
        val found = agents.map { agent ->
            async {
                val ask = JSONObject().put("scope", "stored").put("limit", 50).put("picker", true)
                    .put("query", q).forAgent(agent.id)
                val list = runCatching { Link.call("session.list", ask, 30) }.getOrNull()
                sessionRows(list, agent.id)
            }
        }.awaitAll().flatten()
        if (pc != pcId) return@coroutineScope emptyList()
        ordered(found.filter { it.id !in temp }.distinctBy { it.key })
    }

    // ---- asking again    // ---- asking again ----

    /** A message is being taken back to be asked again. */
    var redoing by mutableStateOf(false)
        private set

    /**
     * The newest message of the user, when it can be asked again or changed: plain words, with
     * nothing being written and nothing waiting for an answer. A message with a picture or a file
     * cannot be asked again, because the picture is not sent a second time.
     */
    val redoable: UserItem?
        get() {
            if (busy || loading || warming || talkOn || recording || transcribing || redoing) return null
            val k = items.indexOfLast { it is UserItem }
            if (k < 0) return null
            val u = items[k] as UserItem
            if (u.text.isBlank() || u.images.isNotEmpty() || u.remote.isNotEmpty() || u.files.isNotEmpty()) return null
            if (k > 0 && items[k - 1] is QuestionItem) return null // an answer to a question of Hermes, not a message
            if (items.any { (it is QuestionItem && !it.answered) || (it is ApprovalItem && it.answer == null) }) return null
            return u
        }

    /**
     * Asks the newest message again, as it was or as [replacement]. The message and the answer to
     * it are taken out of the chat, on the PC as well, so that the model does not read them a
     * second time. Then the message is sent as if it were new.
     */
    fun redo(replacement: String? = null) {
        val asked = redoable ?: return
        val text = (replacement ?: asked.text).trim()
        val sid = sessionId ?: return
        if (text.isEmpty() || !maySend()) return
        val epoch = chatEpoch
        stopSpeaking()
        dropSuggestions()
        redoing = true
        viewModelScope.launch {
            val gone = chatKind == ChatKind.Raw || removeNewest(sid, asked.text, must = true)
            redoing = false
            if (epoch != chatEpoch || sessionId != sid) return@launch
            if (!gone) {
                message = tr("The message could not be taken back.")
                return@launch
            }
            val k = items.indexOfFirst { it.key == asked.key }
            if (k >= 0) items.removeRange(k, items.size)
            send(text)
        }
    }

    // ---- a chat as a file ----

    /**
     * Writes a chat down as a text file, with the marks of Markdown, and hands it to [done]:
     * the chat on screen, or with [row] one of the list. Null when it could not be read.
     */
    fun exportChat(row: SessionRow?, done: (File?) -> Unit) {
        viewModelScope.launch {
            val file = runCatching {
                val open = row == null || (row.id == sessionId && row.profile == chatProfile)
                val name = if (open) title else row!!.title.ifEmpty { row.preview }
                val kind = if (open) chatKind else row!!.kind
                val list: List<Item> = when {
                    open -> items.toList()
                    kind == ChatKind.Raw -> withContext(Dispatchers.IO) {
                        val saved = JSONObject(File(rawFolder(), row!!.id + ".json").readText()).optJSONArray("messages") ?: JSONArray()
                        (0 until saved.length()).mapNotNull { saved.optJSONObject(it) }.map { m ->
                            if (m.str("role") == "user") UserItem("x", m.str("text"), at = m.optLong("at"))
                            else AssistantItem("x", m.str("text"), at = m.optLong("at"))
                        }
                    }
                    else -> {
                        val ask = JSONObject().put("session_id", row!!.id)
                        ask.forAgent(row.profile)
                        historyItems(Link.call("session.resume", ask, 180).optJSONArray("messages") ?: JSONArray())
                    }
                }
                withContext(Dispatchers.IO) { writeChat(name, kind, list) }
            }.getOrNull()
            done(file)
        }
    }

    private fun writeChat(name: String, kind: ChatKind, list: List<Item>): File {
        val stamp = java.text.SimpleDateFormat("yyyy-MM-dd HH:mm", java.util.Locale.ROOT)
        val heading = name.replace(Regex("\\s+"), " ").trim().ifEmpty { tr("Chat") }
        val other = if (kind == ChatKind.Raw) tr("Model") else "Hermes"
        val out = StringBuilder("# ").append(heading).append("\n\n")
        fun head(who: String, at: Long) {
            out.append("## ").append(who)
            if (at > 0) out.append(" · ").append(stamp.format(java.util.Date(at)))
            out.append("\n\n")
        }
        for (it in list) {
            when (it) {
                is UserItem -> {
                    head(tr("You"), it.at)
                    if (it.text.isNotBlank()) out.append(it.text.trim()).append("\n\n")
                    repeat(maxOf(it.images.size, it.remote.size)) { out.append("_[").append(tr("Photo")).append("]_\n\n") }
                    for (f in it.files) out.append("_[").append(tr("File")).append(": ").append(f.name).append("]_\n\n")
                }
                is AssistantItem -> if (!it.streaming && it.text.isNotBlank()) {
                    head(other, it.at)
                    out.append(withoutMediaLines(it.text)).append("\n\n")
                }
                else -> {}
            }
        }
        val dir = File(ctx.cacheDir, "export").apply { mkdirs() }
        dir.listFiles()?.forEach { it.delete() }
        // The part before the first dash is dropped when the file is saved: see Keep.name.
        val safe = heading.replace(Regex("[\\\\/:*?\"<>|]"), " ").trim().take(60).ifEmpty { "chat" }
        return File(dir, "0-$safe.md").apply { writeText(out.toString()) }
    }

    // ---- how the model on the PC is doing ----

    /** One graphics card of the PC and how much of its memory is in use, in MiB. */
    class Gpu(val name: String, val usedMb: Int, val totalMb: Int)

    /**
     * What the PC tells about the model of the chat on screen: whether it is in memory ("loaded",
     * "asleep", "loading", "off" or "unknown"), how many requests it answers and how many wait,
     * each -1 when the model server does not say, and the graphics cards.
     */
    class ModelStatus(val model: String, val state: String, val running: Int, val waiting: Int, val gpus: List<Gpu>)

    /** Null when the model does not run on the PC, or when the PC cannot tell. */
    var modelStatus by mutableStateOf<ModelStatus?>(null)
        private set
    private var statusAsking = false

    /** Asks the PC how the model of the chat on screen is doing. Nothing is sent to the model for it. */
    fun loadModelStatus() {
        if (statusAsking || !pairing.paired || !Link.state.value.online) return
        val direct = chatKind == ChatKind.Raw
        val shown = shownModel
        if (!direct && shown?.local != true) {
            modelStatus = null
            return
        }
        statusAsking = true
        val pc = pcId
        viewModelScope.launch {
            val r = runCatching {
                Link.post("/caduceus/model/status", JSONObject().put("model", if (direct) directPick else shown?.model.orEmpty()).put("direct", direct))
            }.getOrNull()
            statusAsking = false
            if (pc != pcId) return@launch
            modelStatus = if (r == null || !r.optBoolean("local")) null else {
                val cards = r.optJSONArray("gpus") ?: JSONArray()
                ModelStatus(
                    r.str("model"), r.str("state", "unknown"), r.optInt("running", -1), r.optInt("waiting", -1),
                    (0 until cards.length()).mapNotNull { cards.optJSONObject(it) }
                        .map { Gpu(it.str("name"), it.optInt("used_mb"), it.optInt("total_mb")) }.filter { it.totalMb > 0 },
                )
            }
        }
    }

    // ---- the version of the program on the PC ----

    /**
     * The version of Caduceus Link Desktop on the PC in use. Null until the PC has told it, and
     * empty for a PC program too old to tell: versions before 0.1.10 do not know the question.
     */
    var desktopVersion by mutableStateOf<String?>(null)
        private set

    /** Whether the program on the PC is older than this app. Some things the app offers then do nothing. */
    val desktopOlder: Boolean
        get() = desktopVersion?.let { it.isEmpty() || Updates.newer(BuildInfo.VERSION, it) } ?: false

    // ---- the setup check ----
    //
    // The PC program looks at the whole chain, from Hermes to the model servers, and says line by
    // line what works and how to mend what does not. The app only shows it.

    // What the last check found belongs to the PC it was made on. After a change of PC it is not shown.
    private var setupOf by mutableStateOf("")
    private var setupFound by mutableStateOf<List<SetupLine>?>(null)
    private var setupFailed by mutableStateOf("")

    /** The lines of the last check of the PC in use, or null before the first one. */
    val setupLines: List<SetupLine>? get() = setupFound.takeIf { setupOf == pcId }
    val setupError: String get() = setupFailed.takeIf { setupOf == pcId }.orEmpty()
    var setupBusy by mutableStateOf(false)
        private set

    fun checkSetup() {
        if (setupBusy) return
        setupBusy = true
        val pc = pcId
        setupOf = pc
        setupFailed = ""
        viewModelScope.launch {
            try {
                val r = Link.post("/caduceus/setup", JSONObject())
                val list = r.optJSONArray("checks") ?: throw LinkException("", 404)
                val lines = ArrayList<SetupLine>()
                for (i in 0 until list.length()) {
                    val c = list.optJSONObject(i) ?: continue
                    lines += SetupLine(c.str("id"), c.str("title"), c.str("state"), c.str("detail"), c.str("fix"))
                }
                if (pc == setupOf) setupFound = lines
            } catch (e: Exception) {
                if (pc == setupOf) {
                    setupFound = null
                    setupFailed = when {
                        !Link.state.value.online -> tr("The phone is not connected to the PC.")
                        desktopVersion?.let { it.isEmpty() || Updates.newer("0.1.16", it) } != false ->
                            tr("Caduceus Link Desktop on %s is older than 0.1.16 and cannot be checked from here. Update it on the PC.", pairing.pc.ifEmpty { tr("the PC") })
                        else -> tr("Could not check: %s", e.message.orEmpty())
                    }
                }
            }
            setupBusy = false
        }
    }

    /** The PC on which Hermes is known to have the profile for clean chats. Asked again on any other. */
    private var cleanProfileSeenOn = ""

    /**
     * Whether Hermes on the PC lacks the profile that clean and temporary chats live in. Hermes
     * takes a message for such a chat all the same and then never answers it, so the app asks
     * before the first message. A PC program too old to tell is taken as having the profile.
     */
    private suspend fun cleanProfileMissing(): Boolean {
        val pc = pcId
        if (cleanProfileSeenOn == pc) return false
        val r = runCatching { Link.post("/caduceus/model/default", JSONObject().put("profile", CLEAN_PROFILE)) }.getOrNull() ?: return false
        if (r.optBoolean("profile_missing")) return true
        if (r.has("local")) cleanProfileSeenOn = pc
        return false
    }

    private fun learnDesktopVersion() {
        val pc = pcId
        viewModelScope.launch {
            val told = try {
                Link.post("/caduceus/about", JSONObject()).str("version")
            } catch (e: LinkException) {
                if (e.code in 400..599) "" else null // the PC answered, but not to this question: an older program
            } catch (e: Exception) {
                null
            }
            if (pc != pcId || told == null) return@launch
            desktopVersion = told
            // Said once for each pair of versions, not at every start.
            val pair = BuildInfo.VERSION + ">" + told
            if (desktopOlder && prefs.getString(own("desktop_told"), "") != pair) {
                prefs.edit().putString(own("desktop_told"), pair).apply()
                message = tr("Caduceus Link Desktop on %s is older than this app. Update it on the PC.", pairing.pc.ifEmpty { tr("the PC") })
            }
        }
    }

    // ---- the kind of chat ----

    /** What the chat on screen is. */
    var chatKind by mutableStateOf(ChatKind.Hermes)
        private set

    var chatProfile by mutableStateOf("")
        private set
    var agents by mutableStateOf(initialAgents())
        private set
    var unavailableAgents by mutableStateOf(emptySet<String>())
        private set
    private var listVersion = 0
    private var rosterVersion = 0

    // With several agents, show the full directory before expanding a long history.
    fun expandedGroups(): Set<String> = prefs.getStringSet(own("expanded_agents"), null)?.toSet()
        ?: if (agents.size >= 3) emptySet() else setOf("", CLEAN_PROFILE, PHONE_GROUP)

    fun saveExpandedGroups(groups: Set<String>) {
        prefs.edit().putStringSet(own("expanded_agents"), groups).apply()
    }

    fun agentName(id: String): String = agents.firstOrNull { it.id == id }?.label ?: agentLabel(id)

    fun discoverAgents() {
        val pc = pcId
        val version = ++rosterVersion
        viewModelScope.launch { roster(pc, version) }
    }

    private suspend fun roster(pc: String, version: Int): List<ChatAgent> {
        val result = try {
            parseAgents(Link.call("profiles.list", JSONObject().put("include_sessions", false), 12))
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            emptyList()
        }
        if (pc == pcId && version == rosterVersion && result.isNotEmpty()) agents = result
        return agents
    }

    private var rawRuns = 0
    private var rawRun: String? = null // the answer the model is writing now, by the name it was asked under

    /** A request belongs to the profile that owns the session, even after switching chats. */
    private suspend fun hermes(method: String, params: JSONObject, timeoutSeconds: Int = 60): JSONObject {
        val sid = params.str("session_id")
        val owner = if (sid.isBlank() || sid == sessionId) chatProfile
            else prefs.getString(own("agent:$sid"), chatProfile).orEmpty()
        return Link.call(method, params.forAgent(owner), timeoutSeconds)
    }

    // ---- the model a chat runs on ----
    //
    // Hermes can run each chat on a model of its own: one on the PC, or one of a service on the
    // internet. A new chat runs on the model set in Hermes, unless another is picked here first.
    // A chat that has begun keeps its model. A model outside the PC is offered, and used, only
    // after the user has allowed that in the settings.

    /** Whether a chat may run on a model outside the PC. */
    var cloudModels by mutableStateOf(prefs.getBoolean("cloud_models", false))
        private set

    fun changeCloudModels(on: Boolean) {
        cloudModels = on
        prefs.edit().putBoolean("cloud_models", on).apply()
        if (!on && pickedModel?.local != true) pickedModel = null
        if (on && sessionId == null) pickedModel = rememberedPick(chatProfile)
    }

    /** What Hermes offers: every model, and the one it uses when none is named. */
    class ModelList(val all: List<ModelChoice>, val standard: ModelChoice?)

    // Model options and the last manual choice belong to a profile on a specific PC.
    private var modelLists by mutableStateOf(mapOf("" to storedModels(own("models_main")), CLEAN_PROFILE to storedModels(own("models_clean"))))
    private val pendingModels = mutableStateMapOf<String, Long>()
    val modelsLoading get() = chatProfile in pendingModels
    var modelsError by mutableStateOf<String?>(null)
        private set
    private val modelsAsked = HashMap<String, Long>()

    /** The model picked for the new chat on screen, or null for the one set in Hermes. */
    var pickedModel by mutableStateOf(rememberedPick(""))
        private set

    /** The model and its place, as Hermes named them when the chat on screen was begun or opened. */
    private var chatModelIs by mutableStateOf<Pair<String, String>?>(null)

    /** The question whether models outside the PC may be used is on screen. */
    var cloudAsk by mutableStateOf(false)

    private fun modelSuffix(id: String) = when (id) {
        "" -> "main"
        CLEAN_PROFILE -> "clean"
        else -> "profile_$id"
    }

    private fun selectAgent(profile: String) {
        chatProfile = profile
        if (profile !in modelLists) modelLists = modelLists + (profile to storedModels(own("models_" + modelSuffix(profile))))
        pickedModel = rememberedPick(profile)
        modelsError = null
    }

    /** The models Hermes offers for the kind of chat on screen. */
    val modelList: ModelList get() = modelLists[chatProfile] ?: ModelList(emptyList(), null)

    /** The model the chat on screen runs on, or the one a new chat will begin with. Null when it is not known. */
    val shownModel: ModelChoice?
        get() = when {
            chatKind == ChatKind.Raw -> null
            sessionId != null -> chatModelIs?.let { (m, p) ->
                modelList.all.firstOrNull { it.model == m && it.provider == p }
                    ?: modelList.all.firstOrNull { it.provider == p }?.let { ModelChoice(m, p, it.providerName, it.local) }
                    ?: ModelChoice(m, p, p, null)
            }
            else -> pickedModel ?: modelList.standard
        }

    /**
     * The model a chat with the model alone asks the PC for: the one picked in the app for chats
     * with Hermes, when it runs on the PC. Empty when nothing on the PC is picked: then the PC
     * chooses, the model Hermes uses or the first of its model servers that answers.
     */
    val directPick: String get() = rememberedPick("")?.takeIf { it.local == true }?.model.orEmpty()

    /** A model can be picked as long as the chat has not begun. */
    val modelOpen: Boolean get() = chatKind != ChatKind.Raw && sessionId == null

    /**
     * Whether the chat on screen may take a message. It may not when it runs on a model outside
     * the PC and that was not allowed: then the user is asked, and nothing is sent.
     */
    fun maySend(): Boolean {
        if (cloudModels || shownModel?.local != false) return true
        cloudAsk = true
        return false
    }

    private fun storedModels(key: String): ModelList =
        runCatching { readModels(JSONObject(prefs.getString(key, "{}") ?: "{}")) }.getOrDefault(ModelList(emptyList(), null))

    /** What is kept of Hermes's answer to "model.options": the names. The usage figures some services add are dropped. */
    private fun keepModels(r: JSONObject): JSONObject {
        val providers = JSONArray()
        val from = r.optJSONArray("providers") ?: JSONArray()
        for (i in 0 until from.length()) {
            val p = from.optJSONObject(i) ?: continue
            if (p.has("authenticated") && !p.optBoolean("authenticated")) continue
            providers.put(
                JSONObject().put("slug", p.str("slug")).put("name", p.str("name")).put("api_url", p.str("api_url"))
                    .put("is_current", p.optBoolean("is_current")).put("models", p.optJSONArray("models") ?: JSONArray()),
            )
        }
        return JSONObject().put("model", r.str("model")).put("provider", r.str("provider")).put("providers", providers)
            .put("default_model", r.str("default_model")).put("default_local", r.optBoolean("default_local"))
    }

    private fun readModels(r: JSONObject): ModelList {
        val all = ArrayList<ModelChoice>()
        var standard: ModelChoice? = null
        val named = r.str("model")
        val providers = r.optJSONArray("providers") ?: JSONArray()
        for (i in 0 until providers.length()) {
            val p = providers.optJSONObject(i) ?: continue
            val slug = p.str("slug")
            if (slug.isEmpty()) continue
            val local = localAddress(p.str("api_url"))
            val models = p.optJSONArray("models") ?: continue
            for (k in 0 until models.length()) {
                val m = models.optString(k)
                if (m.isEmpty()) continue
                val one = ModelChoice(m, slug, p.str("name").ifEmpty { slug }, local)
                all += one
                if (m == named && (slug == r.str("provider") || p.optBoolean("is_current"))) standard = one
            }
        }
        if (standard == null && named.isNotEmpty()) standard = ModelChoice(named, r.str("provider"), r.str("provider"), null)
        // Hermes names no address for a provider of its own kind, such as "LM Studio", even when
        // the server behind it is the user's own. The PC program reads the address from Hermes's
        // settings and tells whether the model Hermes uses runs at home.
        if (standard != null && standard.local != true && r.optBoolean("default_local") && r.str("default_model") == named) {
            standard = standard.copy(local = true)
        }
        return ModelList(all, standard)
    }

    /** Asks Hermes which models it offers. The answer is kept, so that the next start of the app knows it at once. */
    fun loadModels(force: Boolean = false) {
        if (chatKind == ChatKind.Raw || !pairing.paired || !Link.state.value.online) return
        val profile = chatProfile
        val now = SystemClock.elapsedRealtime()
        if (profile in pendingModels || (!force && now - (modelsAsked[profile] ?: -600_000L) < 120_000)) return
        modelsAsked[profile] = now
        pendingModels[profile] = now
        val pc = pcId
        viewModelScope.launch {
            try {
                val options = Link.call("model.options", JSONObject().put("explicit_only", true).forAgent(profile), 60)
                // Older PC bridges only support these two scopes on the supplemental endpoint.
                if (profile.isEmpty() || profile == CLEAN_PROFILE) {
                    runCatching { Link.post("/caduceus/model/default", JSONObject().put("profile", profile)) }.getOrNull()?.let {
                        options.put("default_model", it.str("model")).put("default_local", it.optBoolean("local"))
                    }
                }
                val kept = keepModels(options)
                if (pc == pcId && modelsAsked[profile] == now) {
                    prefs.edit().putString(own("models_" + modelSuffix(profile)), kept.toString()).apply()
                    modelLists = modelLists + (profile to readModels(kept))
                    if (chatProfile == profile) {
                        modelsError = null
                        if (sessionId == null) pickedModel = rememberedPick(profile)
                    }
                }
            } catch (e: Exception) {
                if (pc == pcId && modelsAsked[profile] == now) {
                    if (profile == chatProfile) modelsError = e.message
                    modelsAsked.remove(profile)
                }
            } finally {
                if (pc == pcId && pendingModels[profile] == now) pendingModels.remove(profile)
            }
        }
    }

    private fun pickKey(profile: String) = own("model_pick_" + modelSuffix(profile))

    private fun rememberedPick(profile: String): ModelChoice? {
        val j = runCatching { JSONObject(prefs.getString(pickKey(profile), "") ?: "") }.getOrNull() ?: return null
        val found = modelLists[profile]?.all.orEmpty().firstOrNull { it.model == j.str("model") && it.provider == j.str("provider") } ?: return null
        return if (found.local == true || cloudModels) found else null
    }

    /** Picks the model of the new chat on screen and of the chats of its kind begun later. Null: the one set in Hermes. */
    fun pickModel(choice: ModelChoice?) {
        if (!modelOpen) return
        if (choice != null && choice.local != true && !cloudModels) {
            cloudAsk = true
            return
        }
        pickedModel = choice
        val key = pickKey(chatProfile)
        if (choice == null) prefs.edit().remove(key).apply()
        else prefs.edit().putString(key, JSONObject().put("model", choice.model).put("provider", choice.provider).toString()).apply()
        if (shownModel?.local != false) wakeModel()
    }

    private fun noteChatModel(info: JSONObject?) {
        val m = info?.str("model").orEmpty()
        chatModelIs = if (m.isEmpty()) null else m to info?.str("provider").orEmpty()
    }

    private fun rawFolder() = File(ctx.filesDir, "rawchats").apply { mkdirs() }

    /**
     * A chat with the model alone lives on the phone and nowhere else: Hermes never sees it. It is
     * written down after every message, so that it is there again when the app is opened.
     */
    private fun saveRaw() {
        val sid = sessionId ?: return
        if (!sid.startsWith("raw-")) return
        if (temporary) return // a temporary chat is never written down
        val list = JSONArray()
        for (it in items) {
            when (it) {
                is UserItem -> if (it.text.isNotBlank()) list.put(JSONObject().put("role", "user").put("text", it.text).put("at", it.at).put("voice", it.voice))
                is AssistantItem -> if (!it.streaming && it.text.isNotBlank()) {
                    val m = JSONObject().put("role", "assistant").put("text", it.text).put("thinking", it.thinking).put("at", it.at)
                    it.took?.let { ms -> m.put("took", ms) }
                    it.rate?.let { r -> m.put("rate", r) }
                    list.put(m)
                }
                else -> {}
            }
        }
        runCatching {
            File(rawFolder(), "$sid.json").writeText(
                JSONObject().put("id", sid).put("title", title).put("updated", System.currentTimeMillis()).put("messages", list).toString(),
            )
        }
    }

    private fun loadRaw(id: String) {
        val j = runCatching { JSONObject(File(rawFolder(), "$id.json").readText()) }.getOrNull()
        items.clear()
        if (j == null) {
            items += NoticeItem(key(), tr("Could not open this chat: %s", id))
        } else {
            val list = j.optJSONArray("messages") ?: JSONArray()
            for (k in 0 until list.length()) {
                val m = list.optJSONObject(k) ?: continue
                if (m.str("role") == "user") {
                    items += UserItem(key(), m.str("text"), voice = m.optBoolean("voice"), at = m.optLong("at"))
                } else {
                    items += AssistantItem(
                        key(), m.str("text"), m.str("thinking"), at = m.optLong("at"),
                        took = m.optLong("took", -1L).takeIf { it >= 0 }, rate = m.optDouble("rate").takeIf { !it.isNaN() },
                    )
                }
            }
            title = j.str("title")
        }
        sessionId = id
        generation = null
        revision = null
        busy = false
        loading = false
    }

    private fun rawRows(): List<SessionRow> = rawFolder().listFiles { f -> f.name.endsWith(".json") }.orEmpty().mapNotNull { f ->
        runCatching {
            val j = JSONObject(f.readText())
            val list = j.optJSONArray("messages") ?: JSONArray()
            val first = (0 until list.length()).mapNotNull { list.optJSONObject(it) }.firstOrNull { it.str("role") == "user" }?.str("text").orEmpty()
            SessionRow(j.str("id"), cleanTitle(j.str("title")), cleanTitle(first), j.optLong("updated") / 1000.0, list.length(), false, ChatKind.Raw)
        }.getOrNull()
    }.filter { it.id.isNotEmpty() }

    /** Sends the conversation so far to the model alone. [note] is put in front of the newest message, unseen. */
    private fun sendRaw(sid: String, note: String?, audioId: String) {
        val messages = JSONArray()
        val newest = items.indexOfLast { it is UserItem }
        for ((k, it) in items.withIndex()) {
            when (it) {
                is UserItem -> if (it.text.isNotBlank()) {
                    messages.put(JSONObject().put("role", "user").put("content", if (k == newest && note != null) "$note\n\n${it.text}" else it.text))
                }
                is AssistantItem -> if (!it.streaming && it.text.isNotBlank()) messages.put(JSONObject().put("role", "assistant").put("content", it.text))
                else -> {}
            }
        }
        val run = "raw" + (++rawRuns)
        rawRun = run
        Link.rawChat(sid, run, thinking, directPick, messages, audioId)
        saveRaw()
    }

    /** Everything handed to the voice for the present answer, in order. */
    private val spokenSource = StringBuilder()

    /** What of the interrupted answer was not said yet. */
    private var unheardRest = ""

    /** The last words of the interrupted answer that were said. */
    private var heardTail = ""

    private fun speakFeed(text: String) {
        spokenSource.append(text)
        Link.speakText(text)
    }

    /** Called just before the voice is stopped by the user. */
    private fun rememberUnheard() {
        if (!audio.isPlaying) return
        val heard = audio.spokenSoFar()
        val source = spokenSource.toString()
        // Find the same place in what was handed to the voice. Pieces come back with their spaces
        // tidied, so letters are counted, not places.
        var letters = heard.count { !it.isWhitespace() }
        var at = 0
        while (at < source.length && letters > 0) {
            if (!source[at].isWhitespace()) letters--
            at++
        }
        unheardRest = source.substring(at).trim()
        heardTail = heard.takeLast(140).substringAfter(' ').trim()
        vlog("the answer was interrupted: " + heard.length + " letters had been said, " + unheardRest.length + " not yet")
        if (Diag.on) Diag.log("last words said: " + heardTail)
    }

    private fun forgetUnheard() {
        unheardRest = ""
        heardTail = ""
    }

    /** "Continue", "продолжай", "дальше": the user wants the interrupted answer to go on. */
    private fun asksToGoOn(heard: String): Boolean {
        val said = spacedWords(heard.lowercase().map { if (it.isLetter() || it == ' ') it else ' ' }.joinToString(""))
        if (said.isEmpty() || said.size > 6) return false
        val plain = said.joinToString(" ")
        return said.any { w -> w in GO_ON_WORDS || GO_ON_STEMS.any { w.startsWith(it) } } || GO_ON_PHRASES.any { plain.contains(it) } ||
            heard.contains("继续") || heard.contains("接着")
    }

    /** Reads the rest of the interrupted answer, from the word the voice had got to. */
    private fun readOn() {
        val rest = unheardRest
        if (Diag.on) Diag.log("reading on from: " + rest.take(120))
        forgetUnheard()
        streaming = false
        streamHeard = false
        unheard = null
        filter = SpeechFilter()
        unspeakableTold = false
        phoneVoices?.let { Link.phoneVoices(it) }
        applySpeechSettings()
        spokenSource.setLength(0)
        Link.speakStart()
        speakFeed(rest)
        Link.speakDone()
        talkPhase = Talk.Thinking // until the first sound
    }

    /** What Hermes is told about an interruption, in front of the user's next words. Not shown in the chat. */
    private fun interruptionNote(): String? {
        if (unheardRest.isBlank() || heardTail.isBlank()) return null
        return VOICE_NOTE + " your previous answer was being read aloud and the user interrupted it. They heard it only up to: \"…" +
            heardTail.replace(']', ')').replace('"', '\'') + "\". They did not hear what came after that.]"
    }
    private val soundsIgnored get() = wordlessHolds >= 2

    /** A car's hands-free connection, or a place where sounds without words keep interrupting. */
    private val noisyPlace get() = audio.callMode || soundsIgnored

    /** Whether a short phrase is one people say to make somebody stop talking. */
    private fun asksToStop(heard: String): Boolean {
        val said = spacedWords(heard.lowercase().map { if (it.isLetter() || it == ' ') it else ' ' }.joinToString(""))
        return said.any { w -> w in STOP_WORDS || STOP_STEMS.any { w.startsWith(it) } } || heard.any { it in "停够谢" }
    }
    private var saidText = "" // what Hermes last said aloud
    private var saidUntil = 0L // when it finished saying it
    private var carry = "" // words of a turn that was cut short, to be joined with what follows
    private var lastSpoken = ""

    // Taking a message back. When the speaker carries on before Hermes has said a word, the message
    // just sent was only half a thought: it is cancelled, and its bubble is rewritten with the rest.
    private var sendCount = 0
    private var takenBackUpTo = 0
    private var lastAdmission: Pair<Int, String>? = null // which send, and Hermes's ID for it
    private var lastUserKey: String? = null
    private var mergeKey: String? = null
    private val cancelled = HashSet<String>()

    private var undoing: kotlinx.coroutines.Job? = null

    /**
     * Takes a sent message out of the chat as if it had never been said. Hermes is told to drop it,
     * and the message, together with the note Hermes writes for a dropped message, is removed from
     * the chat's history. Otherwise the model would later read a half sentence and a failure note.
     */
    /**
     * Removes the newest message of the user from the chat, together with the answer to it, if that
     * message is [text]. Returns true when it is gone.
     *
     * Hermes refuses while it is still busy with the message, and when the chat changed since it
     * was last looked at, for example because the thinking level was set in the same moment. So
     * this looks, tries, and looks again until the message is really gone.
     */
    private suspend fun removeNewest(sid: String, text: String, must: Boolean = false): Boolean {
        for (attempt in 0 until 10) {
            val r = runCatching { hermes("session.resume", JSONObject().put("session_id", sid), 60) }.getOrNull() ?: return false
            if (r.optBoolean("running")) {
                kotlinx.coroutines.delay(300)
                continue
            }
            val messages = r.optJSONArray("messages") ?: return !must
            var row = 0L
            for (i in messages.length() - 1 downTo 0) {
                val m = messages.optJSONObject(i) ?: continue
                if (m.str("role") == "user") {
                    if (isSummary(contentText(m.opt("content")))) continue // Hermes's own summary, not a message of the user
                    if (splitSentFiles(withoutVoiceNote(contentText(m.opt("content")))).first == text.trim()) row = m.optLong("row_id")
                    break // only the newest message of the user is ever taken back
                }
            }
            if (row <= 0) return !must // with [must], a chat whose newest message is another one is left as it is
            val out = runCatching {
                hermes(
                    "session.mutate",
                    JSONObject().put("session_id", sid).put("request_id", UUID.randomUUID().toString())
                        .put("expected_revision", r.optLong("revision")).put("expected_generation", r.optLong("execution_generation"))
                        .put("operation", "rewind").put("payload", JSONObject().put("target_message_id", row)),
                    30,
                )
            }.getOrNull()
            if (out == null) {
                kotlinx.coroutines.delay(250)
                continue
            }
            if (sid == sessionId) {
                if (!out.isNull("revision")) revision = out.optLong("revision")
                if (!out.isNull("execution_generation")) generation = out.optLong("execution_generation")
            }
            // Asked to be sure: Hermes has taken it out, and a second look could take the same
            // words out once more if the message before it said the same.
            if (must) return true
            // and look once more: only a chat without the message counts
        }
        return false
    }

    private fun numberAfter(text: String, key: String): Long? {
        val i = text.indexOf("\"" + key + "\"")
        if (i < 0) return null
        return text.substring(i + key.length + 2).dropWhile { !it.isDigit() }.takeWhile { it.isDigit() }.toLongOrNull()
    }

    /**
     * Changes something about a chat, such as its name. Hermes accepts a change only from someone
     * who knows the present state of the chat, and that state moves on while Hermes works. When it
     * refuses, it says what the counts are now, and the change is tried again with those.
     */
    private suspend fun change(sid: String, operation: String, payload: JSONObject): JSONObject {
        var last: Exception? = null
        for (attempt in 0 until 5) {
            try {
                val r = hermes(
                    "session.mutate",
                    JSONObject().put("session_id", sid).put("request_id", UUID.randomUUID().toString())
                        .put("expected_revision", revision ?: 0L).put("expected_generation", generation ?: 0L)
                        .put("operation", operation).put("payload", payload),
                    30,
                )
                if (sessionId == sid) {
                    if (!r.isNull("revision")) revision = r.optLong("revision")
                    if (!r.isNull("execution_generation")) generation = r.optLong("execution_generation")
                }
                return r
            } catch (e: LinkException) {
                last = e
                val text = e.message.orEmpty()
                val rev = numberAfter(text, "revision")
                val gen = numberAfter(text, "execution_generation")
                if (rev == null || gen == null || sessionId != sid) throw e
                revision = rev
                generation = gen
                kotlinx.coroutines.delay(150)
            }
        }
        throw last ?: IllegalStateException("the chat keeps changing")
    }

    private fun undo(admission: String, text: String) {
        cancelled += admission
        val sid = sessionId ?: return
        val earlier = undoing
        undoing = viewModelScope.launch {
            earlier?.join()
            runCatching { hermes("prompt.cancel", JSONObject().put("session_id", sid).put("admission_id", admission), 30) }
            removeNewest(sid, text)
        }
    }

    // ---- getting a new chat ready before the first question ----

    /** A new chat is being prepared: Hermes is reading its instructions for it. */
    var warming by mutableStateOf(false)
        private set

    /** The chat that was readied with the throwaway message and still carries its name. */
    private var warmedSession: String? = null
    private var warmed: kotlinx.coroutines.CompletableDeferred<Unit>? = null

    /**
     * Before Hermes can answer in a new chat, the model has to read Hermes's long instructions,
     * which takes several seconds. Here that reading is started the moment a conversation begins,
     * while the user is still speaking: a throwaway message is sent, and then removed from the
     * chat again. The first real question then gets its answer as fast as any later one.
     */
    /** Whether a new chat is readied before the first question. */
    var prepareChats by mutableStateOf(prefs.getBoolean("prepare_chats", true))

    fun changePrepareChats(on: Boolean) {
        prepareChats = on
        prefs.edit().putBoolean("prepare_chats", on).apply()
    }

    // A chat that was readied holds nothing until the first real message. The readied chats of
    // each PC are noted, across a restart of the app, until a message is sent to them.
    private fun warmNotes(key: String = own("warmed_chats")): Set<String> = prefs.getStringSet(key, emptySet())?.toSet() ?: emptySet()

    private fun noteWarm(sid: String, profile: String) =
        prefs.edit().putStringSet(own("warmed_chats"), warmNotes() + ((if (profile.isNotEmpty()) "$profile:" else "") + sid)).apply()

    /** A real message goes to the chat: from now on it is a chat like any other. */
    private fun forgetWarm(sid: String, key: String = own("warmed_chats")) {
        val all = warmNotes(key)
        val left = all.filter { it.substringAfter(":") != sid }.toSet()
        if (left.size != all.size) prefs.edit().putStringSet(key, left).apply()
    }

    private var erasingWarm = false

    /**
     * Erases on the PC the chats that were readied for a conversation and then left without a
     * word. Hermes names a chat after its first message, so such a chat would stay in the list of
     * chats, empty, under a name made from the throwaway message. A chat is erased only when it
     * holds nothing but that message at most: it is looked at first.
     */
    private fun eraseUnusedWarm(keep: String? = sessionId) {
        if (erasingWarm) return
        val key = own("warmed_chats")
        val pc = pcId
        val left = warmNotes(key).filter { it.substringAfter(":") != keep }
        if (left.isEmpty()) return
        erasingWarm = true
        viewModelScope.launch {
            undoing?.join() // the throwaway message may still be on its way out
            for (note in left) {
                if (pc != pcId) break
                val profile = note.substringBefore(":", "")
                val sid = note.substringAfter(":")
                if (sid == sessionId) continue // the chat was taken up again meanwhile
                val done = runCatching {
                    val ask = JSONObject().put("session_id", sid).forAgent(profile)
                    val r = Link.call("session.resume", ask, 180)
                    val messages = r.optJSONArray("messages") ?: JSONArray()
                    val empty = (0 until messages.length()).none { i ->
                        val m = messages.optJSONObject(i)
                        m != null && m.str("role") == "user" && !contentText(m.opt("content")).contains(WARM_UP)
                    }
                    if (pc == pcId && empty && !r.optBoolean("running")) mutateChat(sid, profile, "delete", JSONObject())
                    else vlog("a readied chat holds messages and stays")
                }.onFailure { vlog("a readied chat was not erased: " + it.message.orEmpty().take(120)) }.isSuccess
                // A chat Hermes no longer knows is refused every time: it is tried at the next occasion once more, and then given up.
                val tries = prefs.getInt("warm_tries_$sid", 0) + 1
                if (done || tries >= 3) {
                    forgetWarm(sid, key)
                    prefs.edit().remove("warm_tries_$sid").apply()
                } else prefs.edit().putInt("warm_tries_$sid", tries).apply()
            }
            erasingWarm = false
        }
    }

    private fun warmUp() {
        if (chatKind == ChatKind.Raw) return // the model alone has no instructions to read first
        if (!prepareChats || sessionId != null || warming) return
        val epoch = chatEpoch
        warming = true
        val done = kotlinx.coroutines.CompletableDeferred<Unit>()
        warmed = done
        val earlier = undoing
        undoing = viewModelScope.launch {
            earlier?.join()
            runCatching {
                if (epoch != chatEpoch) return@runCatching
                val sid = ensureSession()
                val text = WARM_UP
                warmedSession = sid
                if (!temporary) noteWarm(sid, chatProfile)
                hermes("prompt.submit", JSONObject().put("session_id", sid).put("text", text).put("submission_id", UUID.randomUUID().toString()), 60)
                kotlinx.coroutines.withTimeoutOrNull(90_000) { done.await() }
                val gone = removeNewest(sid, text)
                vlog("new chat warmed up, throwaway message removed: $gone")
            }
            warming = false
        }
    }

    private fun takeBack() {
        if (chatKind == ChatKind.Raw) {
            // The model alone: stop the answer, forget what it had written, and let the question be asked again in full.
            rawRun?.let { cancelled += it }
            sessionId?.let { Link.rawStop(it) }
            items.removeAll { it is AssistantItem && it.streaming }
            mergeKey = lastUserKey
            return
        }
        takenBackUpTo = sendCount
        mergeKey = lastUserKey
        lastAdmission?.let { (n, id) -> if (n == sendCount) undo(id, lastSpoken) }
    }
    private var thinkingBeforeTalk: String? = null

    private var generation: Long? = null
    private var revision: Long? = null // Hermes counts changes to a chat; a change request must name the current count
    private var speakNext = false
    private var counter = 0
    private var recorder: MediaRecorder? = null
    private var recordingFile: File? = null
    private var recordingSince = 0L
    private var player: MediaPlayer? = null
    private var wasOnline = false

    private fun key() = "i${counter++}"

    /**
     * Folder for pictures and audio that the chat keeps showing. It is not the system cache, because
     * Android empties that without notice when the phone runs low on space. [prune] keeps it small.
     */
    private fun kept(name: String) = File(ctx.filesDir, if (name == "media" && pcId.isNotEmpty()) "media-$pcId" else name).apply { mkdirs() }

    private fun prune() {
        val monthAgo = System.currentTimeMillis() - 30L * 24 * 3600 * 1000
        // What a PC sent is kept under the place it has on that PC, so every PC has a folder of its own.
        for (folder in ctx.filesDir.listFiles { f -> f.isDirectory && (f.name == "media" || f.name.startsWith("media-") || f.name == "outgoing") }.orEmpty()) {
            var total = 0L
            for (f in folder.listFiles().orEmpty().sortedByDescending { it.lastModified() }) {
                total += f.length()
                if (total > 200L * 1024 * 1024 || f.lastModified() < monthAgo) f.delete()
            }
        }
    }

    init {
        pairing = try {
            Background.init(app)
        } catch (e: Throwable) {
            pairError = tr("The link code could not start: %s", e.message)
            PairingInfo(false, "", "", "", "")
        }
        // The start may have brought the list of PCs up to date, or gone over to another PC.
        pcs = Pcs.list(ctx)
        if (pcId != Pcs.active(ctx)) {
            pcId = Pcs.active(ctx)
            readPcState()
        }
        viewModelScope.launch { Link.events.collect { onEvent(it) } }
        viewModelScope.launch { Link.voice.collect { onVoice(it) } }
        viewModelScope.launch {
            Link.state.collect { s ->
                if (s.online && !wasOnline) onOnline()
                wasOnline = s.online
            }
        }
        Background.uiSession = { sessionId }
        // A chat that finished while this window was not the one watching it: bring its text up to date.
        Background.onFinishedElsewhere = { sid -> if (sid == sessionId) viewModelScope.launch { resume(sid, quiet = true) } }
        viewModelScope.launch(Dispatchers.IO) { runCatching { prune() } }
    }

    // ---- pairing ----

    suspend fun checkRelay(address: String, save: Boolean): String {
        check(!pcBusy && !pairBusy && pairing.paired)
        val pc = pcId
        pcBusy = true
        try {
            // Finish updating both stores even if the user leaves Settings during the check.
            return kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) {
                val verified = Link.checkRelay(address, save)
                if (save && pcId == pc) {
                    pairing = pairing.copy(relay = verified)
                    pcs = pcs.map { if (it.id == pc) it.copy(relay = verified) else it }
                    Pcs.save(ctx, pcs)
                }
                verified
            }
        } finally {
            pcBusy = false
        }
    }

    /**
     * Pairs with the PC a code comes from, and goes over to it. The PCs paired before stay as they
     * are. A code of a PC that is paired already replaces that pairing and adds nothing.
     */
    fun pair(code: String) {
        if (pairBusy) return
        pairBusy = true
        pairError = null
        viewModelScope.launch {
            try {
                val agent = runCatching { Link.describeCode(code.trim()).third }.getOrDefault("")
                val known = pcs.firstOrNull { agent.isNotEmpty() && it.agent == agent }
                val id = known?.id ?: if (pcs.isEmpty()) "" else Pcs.newId()
                val info = Link.pairIn(Pcs.dir(ctx, id), code.trim(), "${Build.MANUFACTURER} ${Build.MODEL}".trim())
                val pc = Pc(id, info.pc, info.relay, info.agent)
                val next = if (pcs.any { it.id == id }) pcs.map { if (it.id == id) pc else it } else pcs + pc
                Pcs.save(ctx, next)
                pcs = next
                addingPc = false
                goTo(id)
            } catch (e: Exception) {
                pairError = e.message ?: tr("Pairing failed")
            }
            pairBusy = false
        }
    }

    /** Unpairs from the PC in use. If other PCs are paired, the app goes over to the first of them. */
    fun unpair() {
        if (pcBusy) return
        viewModelScope.launch {
            val gone = pcId
            val rest = pcs.filter { it.id != gone }
            leavePc()
            runCatching { Link.forget() }
            // What the app kept for that PC goes with it. Chats with the model alone are kept: they live on the phone.
            val e = prefs.edit()
            for (name in listOf("models_main", "models_clean", "model_pick_main", "model_pick_clean", "temp_chats", "local_speakers", "voice_lock", "synthesis_mode", "fast_stt", "realtime", "realtime1", "stt_language")) e.remove(own(name, gone))
            e.apply()
            if (gone.isNotEmpty()) runCatching { File(ctx.filesDir, "media-$gone").deleteRecursively() }
            Pcs.save(ctx, rest)
            pcs = rest
            if (rest.isNotEmpty()) {
                goTo(rest.first().id)
            } else {
                pairing = runCatching { Link.info() }.getOrDefault(PairingInfo(false, "", "", "", ""))
                readPcState()
                newChat()
                sessions = emptyList()
            }
        }
    }

    /** Goes over to another paired PC: its chats, its models, and a new chat there. */
    fun usePc(id: String) {
        if (pcBusy || pairBusy || (id == pcId && pairing.paired) || pcs.none { it.id == id }) return
        viewModelScope.launch { goTo(id) }
    }

    /** What the app holds in memory for the PC in use, read again after the PC changed. */
    private fun readPcState() {
        speakers = savedSpeakers()
        synthesisMode = prefs.getString(own("synthesis_mode"), "balanced") ?: "balanced"
        synthesisModes = false
        voiceLock = prefs.getBoolean(own("voice_lock"), false)
        fastRecognitionAvailable = false
        realtimeAvailable = false
        fishAvailable = false
        fishVoice = prefs.getBoolean(own("realtime1"), false)
        realtime = prefs.getBoolean(own("realtime"), false)
        fastRecognition = prefs.getBoolean(own("fast_stt"), false)
        speechLanguage = prefs.getString(own("stt_language"), "").orEmpty()
        modelLists = mapOf("" to storedModels(own("models_main")), CLEAN_PROFILE to storedModels(own("models_clean")))
        pendingModels.clear()
        modelsAsked.clear()
        modelsError = null
        pickedModel = rememberedPick(chatProfile)
        modelWaking = false
        wakeAsked = 0L
        wakeFor = ""
        pcVoice = null
        pcSpeakers = emptyMap()
        pcDefaults = emptyMap()
        pinned = readPins()
        modelStatus = null
        desktopVersion = null
    }

    /** Ends what runs for the PC in use: the conversation, the chat on screen, the watch on running chats. */
    private suspend fun leavePc() {
        endTalk()
        newChat() // leaves the chat on screen; a temporary one is erased on its PC, which takes a moment
        kotlinx.coroutines.withTimeoutOrNull(4000) { while (erasing) kotlinx.coroutines.delay(50) }
        Background.forgetAll()
    }

    private suspend fun goTo(id: String) {
        pcBusy = true
        try {
            leavePc()
            Pcs.setActive(ctx, id)
            pcId = id
            pairing = Link.use(Pcs.dir(ctx, id))
            wasOnline = false
            listVersion++
            rosterVersion++
            agents = initialAgents()
            chatProfile = ""
            unavailableAgents = emptySet()
            sessions = emptyList()
            sessionsError = null
            readPcState()
            newChat() // once more, now for the new PC: with the model remembered for it
            if (pairing.paired) {
                sessionsLoading = true
                Link.start()
                // The news that the link is up comes as an event. Should that one be missed, the state is looked at here.
                viewModelScope.launch {
                    for (n in 0 until 120) {
                        kotlinx.coroutines.delay(250)
                        if (pcId != id) return@launch
                        if (!Link.state.value.online) continue
                        if (!wasOnline) {
                            wasOnline = true
                            onOnline()
                        }
                        loadSessions()
                        loadVoice()
                        wakeModel()
                        return@launch
                    }
                    if (pcId == id) sessionsLoading = false
                }
            }
        } catch (e: Exception) {
            message = e.message
        }
        pcBusy = false
    }

    // ---- staying connected ----

    /** Called when the app comes back to the screen. A phone that slept may hold a dead connection. */
    fun onForeground() {
        if (!pairing.paired) return
        viewModelScope.launch {
            val s = Link.state.value
            if (s.state == "offline") {
                runCatching { Link.reconnect() }
            } else if (s.online) {
                val alive = runCatching { Link.call("ping", JSONObject(), 5) }.isSuccess
                if (!alive) runCatching { Link.reconnect() }
            }
            // The app is in front of its user: ask for the model now, so that it is loaded by the
            // time the first question has been said. Right after a start the link may need a moment.
            for (n in 0 until 40) {
                if (Link.state.value.online) break
                kotlinx.coroutines.delay(250)
            }
            wakeModel()
        }
    }

    private fun onOnline() {
        discoverAgents()
        timed = false // the connection broke under an answer: its pieces no longer come in as they are written
        eraseTempChats()
        eraseUnusedWarm()
        if (fishVoice) loadVoice()
        loadModels()
        learnDesktopVersion()
        // A new connection knows nothing about the chat that was open, so open it again.
        val sid = sessionId ?: return
        viewModelScope.launch { resume(sid, quiet = true) }
    }

    // ---- sessions ----

    /**
     * Counts every change of the chat on screen. A message is sent a moment after it was written or
     * spoken, and by then the user may have opened another chat: the count tells that this happened.
     */
    private var chatEpoch = 0

    /**
     * Called whenever the chat on screen is left for another. Words that were waiting to be joined
     * with what follows, the message that could still be taken back, and clips that could be asked
     * for by voice all belong to the chat that is left, and are forgotten here.
     */
    private fun leaveChat() {
        if (fishTalk) endTalk()
        chatEpoch++
        loading = false
        dropSuggestions()
        if (chatKind == ChatKind.Raw) sessionId?.let { Link.rawStop(it) } // nobody is waiting for that answer any more
        carry = ""
        lastSpoken = ""
        talkHeard = ""
        mergeKey = null
        lastUserKey = null
        lastAdmission = null
        deciding = false
        cutIn = false
        wordlessHolds = 0
        lastClips = emptyList()
        clipsUnheard = false
        forgetUnheard()
        spokenSource.setLength(0)
        if (talkOn) {
            Link.speakStop()
            stopTalkClips()
            Link.listenLoud(false)
            audio.muted = false
            streaming = false
            talkPhase = Talk.Listening
        }
    }

    fun newChat(kind: ChatKind = ChatKind.Hermes, temporary: Boolean = false, profile: String = "") {
        stopSpeaking()
        leaveChat()
        newChats++
        thinkingSeen = 0L // a chat that has not begun has no thinking behind it
        // A temporary chat with Hermes runs in the profile without notes about the user: nothing
        // Hermes knows goes into it, and nothing said in it becomes a note.
        chatKind = if (temporary && kind == ChatKind.Hermes) ChatKind.Clean else kind
        this.temporary = temporary
        selectAgent(when (chatKind) {
            ChatKind.Clean -> CLEAN_PROFILE
            ChatKind.Raw -> ""
            ChatKind.Hermes -> profile
        })
        loading = false
        sessionId = null
        chatModelIs = null
        pickedModel = rememberedPick(chatProfile)
        generation = null
        revision = null
        thinking = prefs.getString("thinking", "") ?: ""
        title = ""
        busy = false
        items.clear()
        pendingImages.clear()
        dropPendingFiles()
        eraseTempChats()
        eraseUnusedWarm()
        loadModels()
        wakeModel() // the new chat may need another model than the one before it
    }

    // ---- temporary chats ----

    /** The chat on screen is temporary: it is in no list, and it is erased when it is left. */
    var temporary by mutableStateOf(false)
        private set

    // The temporary chats begun on the PC and not erased yet, kept across a restart of the app:
    // the chat's ID, where the files sent to it lie, and how often erasing was tried.
    // They are noted for each PC apart, and a note is always read and written under the name of the PC it began on.
    private fun tempChats(key: String = own("temp_chats")): JSONObject =
        runCatching { JSONObject(prefs.getString(key, "{}") ?: "{}") }.getOrDefault(JSONObject())

    private fun saveTempChats(all: JSONObject, key: String = own("temp_chats")) = prefs.edit().putString(key, all.toString()).apply()

    private fun rememberTemp(sid: String, paths: List<String> = emptyList()) {
        val all = tempChats()
        val one = all.optJSONObject(sid) ?: JSONObject()
        val list = one.optJSONArray("paths") ?: JSONArray()
        paths.forEach { list.put(it) }
        saveTempChats(all.put(sid, one.put("paths", list)))
    }

    private var erasing = false

    /**
     * Erases the temporary chats that were left: the chat on the PC, and the files sent to it.
     * Hermes erases a chat but keeps its files, so the PC is asked to delete those. A chat that
     * cannot be erased now, because the PC is out of reach, stays noted and is tried again at the
     * next connection.
     */
    private fun eraseTempChats() {
        if (erasing) return
        val key = own("temp_chats")
        val all = tempChats(key)
        val left = all.keys().asSequence().filter { !(temporary && it == sessionId) }.toList()
        if (left.isEmpty()) return
        erasing = true
        viewModelScope.launch {
            for (sid in left) {
                val one = all.optJSONObject(sid) ?: JSONObject()
                val paths = one.optJSONArray("paths")?.let { a -> (0 until a.length()).map { a.optString(it) } }.orEmpty()
                val gone = runCatching {
                    // An answer still being written is stopped first: nobody waits for it.
                    runCatching { Link.call("session.interrupt", JSONObject().put("session_id", sid).put("profile", CLEAN_PROFILE), 20) }
                    mutateChat(sid, CLEAN_PROFILE, "delete", JSONObject())
                    if (paths.isNotEmpty()) Link.forgetFiles(paths)
                }.onFailure { vlog("a temporary chat was not erased: " + it.message.orEmpty().take(120)) }.isSuccess
                val now = tempChats(key)
                val tries = one.optInt("tries") + 1
                // A chat Hermes no longer knows is refused every time: after a few tries it is given up.
                if (gone || tries >= 5) now.remove(sid) else now.put(sid, (now.optJSONObject(sid) ?: one).put("tries", tries))
                saveTempChats(now, key)
                Background.done(sid)
                Background.clear(sid)
            }
            erasing = false
        }
    }

    /**
     * Changes a chat on the PC as a whole: puts it away or erases it. Hermes changes a chat only
     * for somebody who knows its present counts, and tells them when the chat is taken up. The
     * messages are not needed for that.
     */
    private suspend fun mutateChat(id: String, profile: String, operation: String, payload: JSONObject) {
        fun ask(id: String) = JSONObject().put("session_id", id).forAgent(profile)
        val taken = Link.call("session.resume", ask(id).put("omit_messages", true), 180)
        val live = taken.str("session_id").ifEmpty { id }
        var rev = taken.optLong("revision")
        var gen = taken.optLong("execution_generation")
        var attempt = 0
        while (true) {
            try {
                Link.call(
                    "session.mutate",
                    ask(live).put("request_id", UUID.randomUUID().toString())
                        .put("expected_revision", rev).put("expected_generation", gen)
                        .put("operation", operation).put("payload", payload),
                    60,
                )
                break
            } catch (e: LinkException) {
                // The chat changed in between. Hermes says what the counts are now.
                val r = numberAfter(e.message.orEmpty(), "revision")
                val g = numberAfter(e.message.orEmpty(), "execution_generation")
                if (r == null || g == null || ++attempt >= 4) throw e
                rev = r
                gen = g
                kotlinx.coroutines.delay(150)
            }
        }
    }

    private fun sessionRows(reply: JSONObject?, profile: String): List<SessionRow> {
        val list = reply?.optJSONArray("sessions") ?: return emptyList()
        return (0 until list.length()).mapNotNull { i ->
            val it = list.optJSONObject(i) ?: return@mapNotNull null
            val id = it.str("id").ifBlank { it.str("session_id") }
            if (id.isBlank() || it.optBoolean("hidden") || it.optBoolean("archived")) return@mapNotNull null
            SessionRow(
                id, cleanTitle(it.str("title")), cleanTitle(it.str("preview")),
                it.optDouble("last_active_at", it.optDouble("started_at", 0.0)),
                it.optInt("message_count"), it.optBoolean("running"), agentKind(profile), profile,
            )
        }
    }

    fun loadSessions() {
        val version = ++listVersion
        val rosterRequest = ++rosterVersion
        sessionsLoading = true
        sessionsError = null
        eraseTempChats()
        val temp = tempChats().keys().asSequence().toSet()
        val pc = pcId
        viewModelScope.launch {
            try {
                val profiles = roster(pc, rosterRequest)
                if (pcId != pc || version != listVersion) return@launch
                val groups = profiles.map { agent -> async {
                    val results = listOf(false, true).map { stored ->
                        val ask = JSONObject().put("limit", 100).put("picker", true).forAgent(agent.id)
                        if (stored) ask.put("scope", "stored")
                        runCatching { Link.call("session.list", ask, 30) }
                    }
                    val entries = results.flatMap { sessionRows(it.getOrNull(), agent.id) }
                    agent.id to (if (results.all { it.isFailure }) null else entries)
                } }.awaitAll()
                if (pcId != pc || version != listVersion) return@launch
                unavailableAgents = groups.filter { it.second == null }.map { it.first }.toSet()
                val rows = groups.flatMap { it.second.orEmpty() }
                    .filter { it.id !in temp }.distinctBy { it.key }
                // Compare with the last count seen on this phone. First sync never invents unread chats.
                val edit = prefs.edit()
                val oldPins = rows.filter { it.profile == CLEAN_PROFILE && it.id in pinned }
                if (oldPins.isNotEmpty()) {
                    pinned = (pinned - oldPins.map { it.id }.toSet()) + oldPins.map { it.key }
                    edit.putStringSet(own("pinned"), pinned)
                }
                val marked = rows.map { row ->
                    val key = own("seen:" + row.key)
                    val current = row.id == sessionId && row.profile == chatProfile && Background.foreground && !busy
                    val seen = prefs.getInt(key, -1)
                    if (current || seen < 0 || seen > row.messages) edit.putInt(key, row.messages)
                    row.copy(unread = !current && seen >= 0 && row.messages > seen)
                }
                edit.apply()
                sessions = ordered(marked + rawRows())
                if (groups.all { it.second == null } && sessions.isEmpty()) sessionsError = tr("Could not reach Hermes")
            } catch (e: Exception) {
                if (pcId == pc && version == listVersion) {
                    sessionsError = e.message
                    sessions = rawRows()
                }
            } finally {
                if (pcId == pc && version == listVersion) sessionsLoading = false
            }
        }
    }

    /**
     * Takes a chat out of the list of earlier chats. A chat with the model alone lives on this
     * phone and is deleted. A chat of Hermes is hidden, which Hermes on the PC can undo, or with
     * [forGood] erased on the PC together with everything said in it.
     */
    fun removeChat(row: SessionRow, forGood: Boolean) {
        viewModelScope.launch {
            try {
                if (row.kind == ChatKind.Raw) {
                    File(rawFolder(), row.id + ".json").delete()
                } else {
                    mutateChat(
                        row.id, row.profile, if (forGood) "delete" else "archive",
                        if (forGood) JSONObject() else JSONObject().put("archived", true),
                    )
                }
                Background.done(row.id)
                Background.clear(row.id)
                prefs.edit().remove(own("seen:" + row.key)).apply()
                if (row.key in pinned) togglePin(row.key)
                sessions = sessions.filter { it.key != row.key }
                if (row.id == sessionId && chatProfile == row.profile) newChat(row.kind, profile = row.profile) // the chat on screen is gone: a new one of its kind takes its place
            } catch (e: Exception) {
                android.widget.Toast.makeText(ctx, tr("The chat was not removed: %s", e.message), android.widget.Toast.LENGTH_LONG).show()
            }
        }
    }

    /** Counts requests to bring the chat screen to the front, for example from a notification. */
    var chatRequests by mutableStateOf(0)
        private set

    /** Opens a chat by its ID, as a tapped notification asks for. [pc] is the PC the chat is on, when the notification says. */
    fun openSessionById(id: String, pc: String? = null) {
        if (pc != null && pc != pcId && !id.startsWith("raw-")) {
            if (pcs.none { it.id == pc }) {
                message = tr("That chat is on a PC this phone is no longer paired with.")
                return
            }
            viewModelScope.launch {
                goTo(pc)
                for (n in 0 until 60) { // the chat can be opened once the link to its PC is up
                    if (Link.state.value.online || pcId != pc) break
                    kotlinx.coroutines.delay(250)
                }
                if (pcId == pc) openSessionById(id)
            }
            return
        }
        chatRequests++
        if (id == sessionId) {
            Background.clear(id)
            return
        }
        if (tempChats().has(id)) {
            message = tr("That temporary chat is gone.")
            return
        }
        stopSpeaking()
        leaveChat()
        val profile = sessions.firstOrNull { it.id == id }?.profile ?: prefs.getString(own("agent:$id"), "").orEmpty()
        selectAgent(profile)
        chatKind = if (id.startsWith("raw-")) ChatKind.Raw else agentKind(profile)
        sessionId = null
        chatModelIs = null
        loadModels()
        temporary = false
        items.clear()
        pendingImages.clear()
        dropPendingFiles()
        eraseTempChats()
        eraseUnusedWarm(keep = id)
        title = ""
        viewModelScope.launch { resume(id, quiet = false) }
    }

    fun openSession(row: SessionRow) {
        stopSpeaking()
        leaveChat()
        chatKind = row.kind
        selectAgent(row.profile)
        sessionId = null
        generation = null
        revision = null
        busy = false
        loadModels()
        temporary = false
        chatModelIs = null
        items.clear()
        pendingImages.clear()
        dropPendingFiles()
        eraseTempChats()
        eraseUnusedWarm(keep = row.id)
        title = row.title.ifEmpty { row.preview }
        viewModelScope.launch {
            val epoch = chatEpoch
            resume(row.id, quiet = false)
            if (epoch == chatEpoch && sessionId != null) {
                prefs.edit().putInt(own("seen:" + row.key), row.messages).apply()
                sessions = sessions.map { if (it.key == row.key) it.copy(unread = false) else it }
            }
        }
    }

    private suspend fun resume(id: String, quiet: Boolean) {
        if (id.startsWith("raw-")) {
            if (!quiet) loadRaw(id)
            return
        }
        val opening = chatEpoch
        if (!quiet) loading = true
        val wasWaiting = busy && sessionId == id
        try {
            val ask = JSONObject().put("session_id", id)
            val r = Link.call("session.resume", ask.forAgent(chatProfile), 180)
            if (opening != chatEpoch) return
            sessionId = r.str("session_id").ifEmpty { id }
            prefs.edit().putString(own("agent:$sessionId"), chatProfile).apply()
            noteChatModel(r.optJSONObject("info"))
            if (!r.isNull("execution_generation")) generation = r.optLong("execution_generation")
            if (!r.isNull("revision")) revision = r.optLong("revision")
            if (!quiet) {
                // Show the level this chat really runs at. The remembered choice for new chats is not touched.
                val level = r.optJSONObject("info")?.str("reasoning_effort").orEmpty()
                thinking = if (LEVELS.any { it.first == level }) level else ""
            }
            if (warmedSession == null || warmedSession != sessionId) r.optJSONObject("info")?.str("title")?.let { adoptTitle(it) }
            val fresh = historyItems(r.optJSONArray("messages") ?: JSONArray())
            items.clear()
            items.addAll(fresh)
            busy = r.optBoolean("running")
            turnStarted = if (busy) (items.lastOrNull { it is UserItem } as UserItem?)?.at ?: 0L else 0L
            timed = false // an answer picked up on the way was not seen from its start
            thinkingSeen = -1L // the counts of the chat that was open before say nothing about this one
            if (!busy) learnThinkingCount(sessionId)
            val sid = sessionId
            if (sid != null) {
                when {
                    busy -> Background.watch(sid, title, chatProfile)
                    // The answer was finished while the link was down: say so if nobody is looking.
                    wasWaiting -> Background.finished(sid, (items.lastOrNull { it is AssistantItem } as AssistantItem?)?.text.orEmpty())
                    else -> Background.done(sid)
                }
                if (Background.foreground) Background.clear(sid)
            }
            fetchHistoryMedia()
        } catch (e: Exception) {
            if (opening != chatEpoch) return
            if (!quiet) {
                items += NoticeItem(key(), tr("Could not open this chat: %s", e.message))
            }
        }
        loading = false
    }

    /**
     * Asks Hermes how many tokens of thinking the chat has behind it. Hermes tells that number
     * with every answer, as a total, and the app needs the total from before an answer to know how
     * much of the answer was thinking it did not see. Without it no speed is shown for the first
     * answer after a chat was opened, or after the link came back.
     */
    private fun learnThinkingCount(sid: String?) {
        sid ?: return
        val epoch = chatEpoch
        viewModelScope.launch {
            val told = runCatching { hermes("session.stats", JSONObject().put("session_id", sid), 20).optLong("reasoning_tokens", -1L) }.getOrDefault(-1L)
            if (told >= 0 && epoch == chatEpoch && sessionId == sid && thinkingSeen < 0 && !busy) thinkingSeen = told
        }
    }

    private fun contentText(c: Any?): String = when (c) {
        is String -> c
        is JSONArray -> (0 until c.length()).mapNotNull { c.optJSONObject(it) }
            .filter { it.str("type") == "text" }.joinToString("\n") { it.str("text") }
        else -> ""
    }

    private fun historyItems(messages: JSONArray): List<Item> {
        val out = ArrayList<Item>()
        var asked = 0L // when the question of the current turn was sent
        val open = ArrayDeque<Int>() // tool steps whose result has not been seen yet
        for (i in 0 until messages.length()) {
            val m = messages.optJSONObject(i) ?: continue
            val at = (m.optDouble("timestamp", 0.0) * 1000).toLong()
            when (m.str("role")) {
                "user" -> {
                    if (isSummary(contentText(m.opt("content")))) {
                        // Written by Hermes, not by the user: the question it works on stays the last one asked.
                        if ((out.lastOrNull() as? NoticeItem)?.quiet != true) out += NoticeItem(key(), tr("The earlier part of this chat was shortened to a summary, to make room in the model's memory."), quiet = true)
                        continue
                    }
                    val (rest, pictures) = splitSentPictures(withoutVoiceNote(contentText(m.opt("content"))))
                    val (text, files) = splitSentFiles(rest)
                    if (text.isNotBlank() || pictures.isNotEmpty() || files.isNotEmpty()) {
                        out += UserItem(key(), text, remote = pictures, at = at, files = files.map { SentFile(it) })
                    }
                    asked = at
                    open.clear()
                }
                "assistant" -> {
                    val text = contentText(m.opt("content"))
                    val thinking = if (m.isNull("reasoning")) "" else m.str("reasoning")
                    // Thoughts are kept only with a written answer; the steps between tools would bury the chat.
                    if (text.isNotBlank()) {
                        out += AssistantItem(key(), text.trim(), thinking.trim(), at = at, took = if (asked > 0 && at >= asked) at - asked else null)
                    }
                    val calls = m.optJSONArray("tool_calls")
                    if (calls != null) for (k in 0 until calls.length()) {
                        val c = calls.optJSONObject(k) ?: continue
                        val name = c.optJSONObject("function")?.str("name").orEmpty().ifEmpty { c.str("name", "tool") }
                        val given = (c.optJSONObject("function") ?: c).opt("arguments")
                        val args = given as? JSONObject ?: (given as? String)?.let { runCatching { JSONObject(it) }.getOrNull() }
                        out += ToolItem(key(), name, true, at = at, input = if (args != null) toolInput(args) else (given as? String).orEmpty().take(STEP_TEXT))
                        open.addLast(out.lastIndex)
                    }
                }
                "tool" -> open.removeFirstOrNull()?.let { k ->
                    val t = out[k] as ToolItem
                    out[k] = t.copy(took = if (at >= t.at && t.at > 0) at - t.at else t.took, output = toolOutput(contentText(m.opt("content"))))
                }
            }
        }
        return out
    }

    // ---- sending ----

    private suspend fun ensureSession(): String {
        sessionId?.let { return it }
        if (chatKind == ChatKind.Raw) { // nothing to create on the PC: the chat exists on the phone only
            val sid = "raw-" + UUID.randomUUID()
            sessionId = sid
            return sid
        }
        val creating = chatEpoch
        val owner = chatProfile
        val create = JSONObject().put("request_id", UUID.randomUUID().toString()).put("source", "gui").put("yolo", autoApprove)
        if (chatKind == ChatKind.Clean) {
            if (cleanProfileMissing()) throw LinkException(tr(NO_CLEAN_PROFILE))
            create.put("profile", CLEAN_PROFILE)
        }
        if (temporary) create.put("hidden", true) // in no list of chats, on the phone or on the PC
        if (thinking.isNotEmpty()) create.put("reasoning", thinking)
        pickedModel?.let { create.put("model", it.model).put("provider", it.provider) }
        if (creating != chatEpoch) throw CancellationException("Chat changed")
        val r = Link.call("session.create", create.forAgent(owner))
        val sid = r.getString("session_id")
        if (creating != chatEpoch) throw CancellationException("Chat changed")
        prefs.edit().putString(own("agent:$sid"), owner).apply()
        noteChatModel(r.optJSONObject("info"))
        if (temporary) rememberTemp(sid)
        sessionId = sid
        // A chat that has just begun has no thinking behind it. The message that began it is on
        // its way already, so the count from before it is set here as well.
        thinkingSeen = 0L
        if (thinkingBefore < 0) thinkingBefore = 0L
        if (!r.isNull("execution_generation")) generation = r.optLong("execution_generation")
        if (!r.isNull("revision")) revision = r.optLong("revision")
        return sid
    }

    fun send(input: String, voice: Boolean = false, audioId: String = "") {
        val text = input.trim()
        val images = pendingImages.toList()
        val files = pendingFiles.toList()
        if (text.isEmpty() && images.isEmpty() && files.isEmpty()) return
        if (!maySend()) return
        if (chatKind == ChatKind.Raw && (images.isNotEmpty() || files.isNotEmpty())) {
            message = tr("Pictures and files need a Hermes chat.")
            return
        }
        dropSuggestions() // the model is wanted for the message itself now
        stopAsked = false

        val open = pendingQuestion
        if (open != null && images.isEmpty() && files.isEmpty()) {
            if (voice) spokenChoice(open, text) else answerQuestion(open, text)
            return
        }

        pendingImages.clear()
        pendingFiles.clear() // the copies are deleted once they are sent
        stopSpeaking()
        val interrupted = if (voice) interruptionNote() else null
        val note = if (voice && realtimeTalk) {
            (interrupted?.removeSuffix("]") ?: VOICE_NOTE) +
                " Speak in the user's language. For simple questions give just the requested fact. Otherwise use one or two short sentences without formatting unless asked for more detail.]"
        } else interrupted
        forgetUnheard()
        spokenSource.setLength(0)
        if (Diag.on) Diag.log("sent to Hermes: " + (note?.let { "$it " } ?: "") + text)
        if (title.isEmpty()) title = text.take(60).ifEmpty { files.firstOrNull()?.name ?: tr("Photo") }
        val count = ++sendCount
        val merge = items.indexOfFirst { it.key == mergeKey }
        if (voice && merge >= 0) {
            items[merge] = (items[merge] as UserItem).copy(text = text)
        } else {
            val item = UserItem(key(), text, images, voice, files = files.map { SentFile(it.name, it.size) })
            items += item
            lastUserKey = item.key
        }
        mergeKey = null
        turnStarted = System.currentTimeMillis()
        timed = true
        writeFrom = 0L
        writeMs = 0L
        turnTokens = -1L
        tokensBefore = 0L
        thinkingBefore = thinkingSeen
        thoughtsCame = false
        busy = true
        speakNext = voice
        audio.stopPlaying()
        streaming = talkOn || speakReplies || voice
        streamHeard = false
        if (streaming) {
            filter = SpeechFilter()
            unspeakableTold = false
            phoneVoices?.let { Link.phoneVoices(it) }
            applySpeechSettings()
            Link.speakStart()
        }
        val epoch = chatEpoch
        val meant = sessionId
        val profile = chatProfile
        val dispatchPc = pcId
        val temp = temporary
        viewModelScope.launch {
            var moved = false
            try {
                undoing?.join() // a message being taken back must be gone before the next one arrives
                // Taking a message back can take many seconds, and the user may have opened another
                // chat meanwhile. What was said belongs to the chat it was said in, never to the one
                // that happens to be open now.
                moved = epoch != chatEpoch
                if (dispatchPc != pcId || (moved && meant == null)) return@launch // it was meant for a new chat that was never begun
                val sid = if (moved) meant!! else ensureSession()
                if (sid.startsWith("raw-")) {
                    if (!moved) {
                        // The answer arrives over a connection of this app alone. Android stops an
                        // app that is not on screen, and the answer broke off when the screen went
                        // dark. Watching the chat keeps the app alive until the answer is complete.
                        Background.watch(sid, title, chatProfile)
                        sendRaw(sid, note, audioId)
                    }
                    return@launch
                }
                if (moved) vlog("the chat was changed meanwhile: the message goes to the chat it was said in")
                Background.watch(sid, if (moved) text.take(60) else title, profile)
                val attachments = JSONArray()
                val kept = ArrayList<String>() // where on the PC the pictures and files of this message lie
                for (f in images) {
                    val a = Link.attach(sid, f, profile)
                    attachments.put(JSONObject().put("path", a.getString("path")).put("mime", a.str("mime", "image/jpeg")))
                    kept += a.getString("path")
                }
                // A file that is no picture is named in the message itself, by the words Hermes
                // gives for it. Hermes reads a text on its own and opens anything else with its tools.
                val refs = ArrayList<String>()
                for (f in files) {
                    val a = Link.attachFile(sid, f.file, f.name, f.mime, profile)
                    refs += a.getString("ref_text")
                    a.str("path").takeIf { it.isNotEmpty() }?.let { kept += it }
                }
                if (temp) rememberTemp(sid, kept)
                files.forEach { it.file.parentFile?.deleteRecursively() }
                val words = text.ifEmpty {
                    when {
                        files.size == 1 && images.isEmpty() -> "Please look at this file."
                        files.isNotEmpty() -> "Please look at these files."
                        else -> "Please look at this picture."
                    }
                }
                val params = JSONObject().put("session_id", sid)
                    .put("text", (note?.let { "$it\n\n" } ?: "") + (if (refs.isEmpty()) "" else refs.joinToString("\n") + "\n\n") + words)
                    .put("submission_id", UUID.randomUUID().toString())
                if (attachments.length() > 0) params.put("attachments", attachments)
                forgetWarm(sid)
                if (dispatchPc != pcId) return@launch
                val admission = Link.call("prompt.submit", params.forAgent(profile), 120).str("admission_id")
                moved = epoch != chatEpoch
                if (moved) return@launch // the rest is bookkeeping for the chat on screen
                if (warmedSession == sid && text.isNotBlank()) {
                    // Hermes named the chat after the throwaway message. Name it after the real first one.
                    warmedSession = null
                    nameChat(sid, text.replace(Regex("\\s+"), " ").trim().take(60))
                } else if (files.isNotEmpty() && !temp && items.count { it is UserItem } == 1) {
                    // Hermes names a chat after the start of its first message, and with a file
                    // that is the place where the file lies on the PC. The chat is named after
                    // the user's words, or after the file.
                    nameChat(sid, text.replace(Regex("\\s+"), " ").trim().take(60).ifEmpty { files.first().name.take(60) })
                }
                if (admission.isNotEmpty()) {
                    if (count <= takenBackUpTo) undo(admission, text) else lastAdmission = count to admission
                }
            } catch (e: Exception) {
                files.forEach { it.file.parentFile?.deleteRecursively() }
                if (moved || epoch != chatEpoch) return@launch
                busy = false
                if (talkOn) talkPhase = Talk.Listening
                items += NoticeItem(key(), tr("Not sent: %s", e.message))
            }
        }
    }

    /** A name Hermes has not taken yet: which chat, and the name. */
    private var nameOwed: Pair<String, String>? = null

    /**
     * Names a chat. Hermes lets no two chats have the same name, so a first message that began an
     * earlier chat too ("Hello") is refused as a name: then the time of day is added. If Hermes
     * refuses that as well, the name stays owed and is offered again when the answer is complete.
     */
    private fun nameChat(sid: String, name: String) {
        nameOwed = sid to name
        viewModelScope.launch {
            val timed = name.take(52) + " · " + java.text.SimpleDateFormat("HH:mm", java.util.Locale.ROOT).format(java.util.Date())
            for (candidate in listOf(name, timed)) {
                val taken = runCatching { change(sid, "rename", JSONObject().put("title", candidate)) }
                    .onFailure { vlog("the chat was not named \"" + candidate.take(40) + "\": " + it.message.orEmpty().take(120)) }
                    .isSuccess
                if (taken) {
                    if (nameOwed?.first == sid) nameOwed = null
                    return@launch
                }
            }
        }
    }

    fun stop() {
        val sid = sessionId ?: return
        stopAsked = true
        if (chatKind == ChatKind.Raw) {
            Link.rawStop(sid) // the answer so far is kept: it arrives as a finished, interrupted answer
            return
        }
        viewModelScope.launch {
            val p = JSONObject().put("session_id", sid)
            generation?.let { p.put("execution_generation", it) }
            runCatching { hermes("session.interrupt", p, 30) }.onFailure { message = tr("Could not stop: %s", it.message) }
        }
    }

    fun answerApproval(item: ApprovalItem, choice: String) {
        val sid = sessionId ?: return
        replace(item, item.copy(answer = choice))
        viewModelScope.launch {
            val p = JSONObject().put("session_id", sid).put("prompt_id", item.promptId).put("choice", choice)
            (item.generation ?: generation)?.let { p.put("execution_generation", it) }
            runCatching { hermes("approval.respond", p, 60) }.onFailure {
                replace(item.copy(answer = choice), item)
                message = tr("Answer not delivered: %s", it.message)
            }
        }
    }

    fun pickChoice(item: QuestionItem, index: Int) {
        val q = pendingQuestion ?: return
        if (q.key != item.key || q.sending || index !in q.choices.indices) return
        if (!q.multi) {
            answerQuestion(q, q.choices[index])
            return
        }
        val next = if (index in q.selected) q.selected - index else q.selected + index
        replace(q, q.copy(selected = next))
    }

    fun confirmChoices(item: QuestionItem) {
        val q = pendingQuestion ?: return
        if (q.key != item.key || !q.multi || q.sending || q.selected.isEmpty()) return
        val labels = q.choices.filterIndexed { i, _ -> i in q.selected }
        answerQuestion(q, JSONArray(labels).toString(), labels.joinToString(", ") { ChoiceSpeech.label(it) })
    }

    private fun answerQuestion(item: QuestionItem, text: String, display: String = text) {
        val sid = sessionId ?: return
        if (item != pendingQuestion || item.sending || text.isBlank()) return
        val epoch = chatEpoch
        replace(item, item.copy(sending = true))
        if (talkOn) {
            stopQuestionSpeech()
            talkPhase = Talk.Thinking
        }
        val p = JSONObject().put("session_id", sid).put("prompt_id", item.promptId).put("answer", text)
        (item.generation ?: generation)?.let { p.put("execution_generation", it) }
        viewModelScope.launch {
            val result = runCatching { hermes("clarify.respond", p, 60) }
            if (epoch != chatEpoch || sid != sessionId) return@launch
            val index = items.indexOfFirst { it.key == item.key }
            val current = items.getOrNull(index) as? QuestionItem ?: return@launch
            if (result.isFailure) {
                if (!current.answered) {
                    replace(current, current.copy(sending = false))
                    if (talkOn) talkPhase = Talk.Choosing
                    message = tr("Answer not delivered: %s", result.exceptionOrNull()?.message)
                }
                return@launch
            }
            if (!current.answered) settleQuestion(current)
            if (result.getOrNull()?.str("status") != "already_resolved") {
                items.add(index + 1, UserItem(key(), display))
            }
        }
    }

    // Both the RPC and the settled event can arrive first. Resume the answer once.
    private fun settleQuestion(q: QuestionItem) {
        val active = pendingQuestion?.key == q.key
        replace(q, q.copy(answered = true, sending = false))
        if (!active || !talkOn) return
        val next = pendingQuestion
        if (next != null) {
            readQuestion(next)
            return
        }
        stopQuestionSpeech()
        talkPhase = Talk.Thinking
        filter = SpeechFilter()
        streaming = true
        streamHeard = false
        applySpeechSettings()
        Link.speakStart()
    }

    private fun stopQuestionSpeech() {
        streaming = false
        unheard = null
        carry = ""
        lastSpoken = ""
        cutIn = false
        deciding = false
        talkHeard = ""
        soundSince = 0L
        spokenSource.setLength(0)
        forgetUnheard()
        Link.speakStop()
        audio.stopPlaying()
        Link.listenLoud(false)
        audio.muted = false
    }

    private fun readQuestion(q: QuestionItem, feedback: String? = null) {
        if (!talkOn || q.sending) return
        stopQuestionSpeech()
        talkPhase = Talk.Choosing
        val text = feedback ?: buildString {
            append(speakable(q.question))
            if (lastOrNull() !in listOf('.', '!', '?', '。', '？', '！')) append('.')
            q.choices.forEachIndexed { index, choice ->
                append(" ").append(tr("Option %d, %s.", index + 1, speakable(ChoiceSpeech.label(choice))))
            }
            if (q.multi) append(" ").append(tr("Say your choices, then say confirm."))
        }
        applySpeechSettings()
        Link.speakStart()
        Link.speakText(text)
        Link.speakDone()
    }

    private fun spokenChoice(q: QuestionItem, text: String) {
        if (q.sending || text.isBlank()) return
        if (q.choices.isEmpty()) {
            answerQuestion(q, text)
            return
        }
        val retry = tr("Say the option number or name, or say repeat.")
        when (val parsed = ChoiceSpeech.parse(text, q.choices, q.multi)) {
            ChoiceSpeech.Repeat -> readQuestion(q)
            ChoiceSpeech.Unknown -> readQuestion(q, retry)
            ChoiceSpeech.Confirm -> if (q.selected.isEmpty()) readQuestion(q, retry) else confirmChoices(q)
            is ChoiceSpeech.Pick -> {
                if (!q.multi) {
                    pickChoice(q, parsed.indices.single())
                    return
                }
                val next = q.copy(selected = q.selected + parsed.indices)
                replace(q, next)
                if (parsed.confirm) confirmChoices(next) else {
                    val labels = next.selected.sorted().joinToString(", ") { speakable(ChoiceSpeech.label(q.choices[it])) }
                    readQuestion(next, tr("Selected %s. Say confirm or add another choice.", labels))
                }
            }
        }
    }

    private fun replace(old: Item, new: Item) {
        val i = items.indexOfFirst { it.key == old.key }
        if (i >= 0) items[i] = new
    }

    // ---- events from Hermes ----

    private fun streamingIndex(): Int {
        val i = items.lastIndex
        return if (i >= 0 && (items[i] as? AssistantItem)?.streaming == true) i else -1
    }

    private fun appendToStream(text: String = "", thinking: String = "") {
        if (text.isEmpty() && thinking.isEmpty()) return
        val i = streamingIndex()
        if (i < 0) {
            items += AssistantItem(key(), text, thinking, streaming = true)
        } else {
            val a = items[i] as AssistantItem
            items[i] = a.copy(text = a.text + text, thinking = a.thinking + thinking)
        }
    }

    /** Ends the bubble being written, for example when a tool starts. An empty one is dropped. */
    private fun sealStream() {
        val i = streamingIndex()
        if (i < 0) return
        val a = items[i] as AssistantItem
        if (a.text.isBlank() && a.thinking.isBlank()) items.removeAt(i) else items[i] = a.copy(streaming = false)
    }

    private fun onEvent(e: JSONObject) {
        val sid = e.str("session_id")
        if (warming && sid.isNotEmpty() && sid == warmedSession && sid != sessionId && e.str("type") == "message.complete") warmed?.complete(Unit)
        if (sid.isNotEmpty() && sid != sessionId) return
        if (e.str("admission_id").let { it.isNotEmpty() && it in cancelled }) return // an answer to a message that was taken back
        if (warming) { // the throwaway message is never shown
            if (e.str("type") == "message.complete") warmed?.complete(Unit)
            // The thinking it cost is counted all the same, or the first real answer would seem to hold it.
            if (e.str("type") == "session.usage") e.optJSONObject("payload")?.optLong("reasoning_tokens", -1L)?.let { if (it >= 0) thinkingSeen = it }
            return
        }
        val p = e.optJSONObject("payload") ?: JSONObject()
        if (!p.isNull("execution_generation")) generation = p.optLong("execution_generation")
        when (e.str("type")) {
            "message.start" -> {
                busy = true
                dropSuggestions() // an answer is being written, perhaps to a message sent from elsewhere
            }
            "message.delta" -> {
                writingStarts()
                appendToStream(text = p.str("text"))
                if (streaming) speakFeed(filter.feed(p.str("text")))
            }
            "reasoning.delta" -> {
                writingStarts()
                thoughtsCame = true
                appendToStream(thinking = p.str("text"))
            }
            "tool.generating" -> writingStarts() // the model writes what a tool is to do
            "session.usage" -> {
                p.optLong("last_turn_tokens", -1L).let { if (it >= 0) turnTokens = it }
                p.optLong("reasoning_tokens", -1L).let { if (it >= 0) thinkingSeen = it }
            }
            "tool.start" -> {
                writingStops()
                writeMs = 0L // the call that asked for the tool is over; the next one is timed afresh
                tokensBefore = -1L
                thinkingBefore = -1L
                thoughtsCame = false
                sealStream()
                items += ToolItem(key(), p.str("name", "tool"), false, id = p.str("tool_id"), input = toolInput(p.optJSONObject("args")))
            }
            "tool.complete" -> {
                val id = p.str("tool_id")
                val i = items.indexOfLast { it is ToolItem && !it.done && id.isNotEmpty() && it.id == id }
                    .let { found -> if (found >= 0) found else items.indexOfLast { it is ToolItem && !it.done } }
                if (i >= 0) items[i] = (items[i] as ToolItem).let {
                    it.copy(
                        done = true, took = System.currentTimeMillis() - it.at,
                        input = it.input.ifEmpty { toolInput(p.optJSONObject("args")) }, output = toolOutput(p.opt("result")),
                    )
                }
            }
            "approval.request" -> {
                sealStream()
                items += ApprovalItem(
                    key(), p.str("prompt_id"), if (p.isNull("execution_generation")) null else p.optLong("execution_generation"),
                    title = firstText(p, "description").ifEmpty { tr("Hermes asks for permission") },
                    detail = firstText(p, "command"),
                    choices = strings(p.optJSONArray("choices")).ifEmpty { listOf("once", "deny") },
                )
            }
            "clarify.request" -> {
                if (items.any { it is QuestionItem && it.promptId == p.str("prompt_id") }) return
                sealStream()
                val choices = strings(p.optJSONArray("choices"))
                val question = QuestionItem(
                    key(), p.str("prompt_id"), if (p.isNull("execution_generation")) null else p.optLong("execution_generation"),
                    firstText(p, "question").ifEmpty { tr("Hermes has a question.") },
                    choices = choices,
                    multi = choices.isNotEmpty() && p.optBoolean("multi_select"),
                )
                items += question
                if (pendingQuestion == question) readQuestion(question)
            }
            // The request was answered somewhere else, for example from the notification.
            "approval.settled" -> {
                val i = items.indexOfLast { it is ApprovalItem && it.promptId == p.str("prompt_id") && it.answer == null }
                if (i >= 0) items[i] = (items[i] as ApprovalItem).copy(answer = p.str("choice").ifEmpty { "once" })
            }
            "clarify.settled" -> {
                val i = items.indexOfLast { it is QuestionItem && it.promptId == p.str("prompt_id") && !it.answered }
                if (i >= 0) settleQuestion(items[i] as QuestionItem)
            }
            "error" -> items += NoticeItem(key(), p.str("message", "Something went wrong on the PC."))
            "session.info" -> if (warmedSession == null || warmedSession != sessionId) adoptTitle(p.str("title")) // not the name made from the throwaway message
            "message.complete" -> complete(p)
        }
    }

    /** Takes a title from Hermes unless it says less than the one already shown. */
    private fun adoptTitle(raw: String) {
        val t = cleanTitle(raw)
        if (t.isNotEmpty() && (t != tr("Photo") || title.isEmpty())) title = t
    }

    private fun strings(a: JSONArray?): List<String> =
        if (a == null) emptyList() else (0 until a.length()).map { a.optString(it) }.filter { it.isNotBlank() }

    private fun firstText(p: JSONObject, vararg names: String): String {
        for (n in names) {
            val v = p.opt(n)
            if (v is String && v.isNotBlank()) return v
        }
        return ""
    }

    private fun complete(p: JSONObject) {
        if (pendingQuestion != null) {
            if (talkOn) {
                stopQuestionSpeech()
                talkPhase = Talk.Listening
            }
            for (k in items.indices) (items[k] as? QuestionItem)?.takeIf { !it.answered }?.let {
                items[k] = it.copy(answered = true, sending = false)
            }
        }
        val text = p.str("text")
        var i = streamingIndex()
        val now = System.currentTimeMillis()
        val took = if (turnStarted > 0) now - turnStarted else null
        writingStops()
        // A chat with the model alone brings the count in this event; Hermes said it just before.
        val own = p.optLong("turn_tokens", -1L) // a chat with the model alone: counted on the way, thinking already seen to
        val all = own.takeIf { it > 0 } ?: turnTokens
        var tokens = if (all > 0 && tokensBefore >= 0) all - tokensBefore else -1L
        if (own <= 0 && tokens > 0 && !thoughtsCame) {
            // No speed is better than a wrong one: without the count of the hidden thinking none is shown.
            tokens = if (thinkingBefore >= 0 && thinkingSeen >= thinkingBefore) tokens - (thinkingSeen - thinkingBefore) else -1L
        }
        // The first piece comes when its token is written, so the pieces after it fill the time.
        // An answer written in under a third of a second is too short to measure.
        val rate = if (timed && tokens >= 8 && writeMs >= 300) (tokens - 1) * 1000.0 / writeMs else null
        timed = false
        if (i < 0 && text.isNotBlank()) {
            items += AssistantItem(key(), text, at = now, took = took, rate = rate)
            i = items.lastIndex
        } else if (i >= 0) {
            val a = items[i] as AssistantItem
            // The final text is authoritative: it repairs anything the stream may have lost on the way.
            items[i] = a.copy(text = text.ifBlank { a.text }, streaming = false, at = now, took = took, rate = rate)
        }
        turnStarted = 0L
        // Tools that never reported their end are not left spinning.
        for (k in items.indices) (items[k] as? ToolItem)?.takeIf { !it.done }?.let { items[k] = it.copy(done = true) }
        busy = false
        if (chatKind == ChatKind.Raw) saveRaw()
        if (talkOn && talkPhase == Talk.Thinking && !audio.isPlaying && text.isBlank()) talkPhase = Talk.Listening
        if (!p.isNull("error") && p.str("error").isNotBlank()) items += NoticeItem(key(), p.str("error"))
        if (i < 0) return
        val done = items[i] as AssistantItem
        nameOwed?.let { (sid, name) -> if (sid == sessionId) nameChat(sid, name) else nameOwed = null }
        fetchMedia(done, fresh = true) // a new answer: what it names may have changed since it was last fetched
        saidText = withoutMediaLines(done.text)
        if (Diag.on) Diag.log("Hermes's answer in full: " + saidText.take(4000))
        if (streaming) {
            speakFeed(filter.finish())
            Link.speakDone() // the player stops by itself when Hermes reports that all sound was delivered
            streaming = false
            // If the live channel produces no sound, the finished answer is read the plain way.
            // Whether it does is for the channel to say: it reports a start, an end or a failure
            // (see onVoice). Guessing from a short wait made short answers be read twice, slightly
            // apart, whenever the first sound took longer than the wait. The long wait here is only
            // for a channel that never reports anything at all.
            if (!streamHeard && withoutMediaLines(done.text).isNotBlank()) {
                unheard = done
                viewModelScope.launch {
                    kotlinx.coroutines.delay(15_000)
                    if (unheard === done) readUnheard()
                }
            }
        } else if ((speakReplies || speakNext) && withoutMediaLines(done.text).isNotBlank()) {
            speak(done)
        }
        speakNext = false
        val broken = stopAsked || p.optBoolean("interrupted") || (!p.isNull("error") && p.str("error").isNotBlank())
        stopAsked = false
        if (!broken) askSuggestions(done)
    }

    // ---- files coming from the PC ----

    private fun fetchHistoryMedia() {
        items.filterIsInstance<AssistantItem>().takeLast(20).forEach { fetchMedia(it) }
    }

    /** Brings one picture from the PC into the cache, or returns the copy already there. */
    /** Fetches a picture that an answer shows by its web address. Only secure addresses, and nothing huge. */
    private suspend fun fetchFromWeb(address: String): File? = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) {
        val dest = File(kept("media"), "${address.hashCode().toUInt()}-web")
        if (dest.exists()) return@withContext dest
        runCatching {
            val c = java.net.URL(address).openConnection() as java.net.HttpURLConnection
            c.connectTimeout = 10_000
            c.readTimeout = 20_000
            try {
                c.inputStream.use { input ->
                    val part = File(dest.path + ".part")
                    part.outputStream().use { out ->
                        val buf = ByteArray(65536)
                        var total = 0L
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            total += n
                            if (total > 12_000_000) throw java.io.IOException("too large")
                            out.write(buf, 0, n)
                        }
                    }
                    part.renameTo(dest)
                }
            } finally {
                c.disconnect()
            }
            dest
        }.getOrNull()?.takeIf { it.exists() }
    }

    /**
     * Fetches a file from the PC and keeps it. A file fetched before is used again, unless [fresh]:
     * Hermes often corrects a picture and saves it under the same name, so what a new answer names
     * is fetched again, and the copy kept from before is only the fallback.
     *
     * [profile] identifies the owner of the chat. Hermes keeps the chats of
     * each profile apart and finds such a chat only under the name of its profile.
     */
    private suspend fun fetchPicture(path: String, sid: String, profile: String, fresh: Boolean = false): File? {
        val dir = kept("media")
        val name = path.substringAfterLast('/').substringAfterLast('\\')
        val dest = File(dir, "${(profile + path).hashCode().toUInt()}-$name")
        if (dest.exists() && !fresh) return dest
        val incoming = File(dest.path + ".new")
        val ask = "/api/fs/download?path=${enc(path)}"
        val chat = "&session_id=${enc(sid)}" + if (profile.isNotEmpty()) "&profile=${enc(profile)}" else ""
        var tried = runCatching { Link.getFile(ask + chat, incoming) }
        var got = tried.isSuccess && incoming.length() > 0
        if (!got && profile == CLEAN_PROFILE) {
            // A PC program from before 0.1.12 cannot name the profile to Hermes. Asked without the
            // chat, Hermes still hands out a file that the answer names by its full path.
            incoming.delete()
            tried = runCatching { Link.getFile(ask, incoming) }
            got = tried.isSuccess && incoming.length() > 0
        }
        // A model sometimes names a file it never made. Hermes says so, and so does the chat.
        if (tried.exceptionOrNull()?.message.equals("File not found", ignoreCase = true)) absent += path else absent -= path
        if (got) {
            dest.delete()
            incoming.renameTo(dest)
        } else {
            incoming.delete()
        }
        return dest.takeIf { it.exists() }
    }

    /** Files an answer names that the PC does not have. */
    private val absent = HashSet<String>()

    private val loadingSent = mutableSetOf<String>()

    fun fetchSent(item: UserItem) {
        val sid = sessionId ?: return
        val profile = chatProfile
        val epoch = chatEpoch
        if (item.imagesFetched || !loadingSent.add(item.key)) return
        viewModelScope.launch {
            try {
                val files = mutableListOf<File>()
                val missing = mutableListOf<SentFile>()
                for (path in item.remote) {
                    if (epoch != chatEpoch || sid != sessionId) return@launch
                    val picture = fetchPicture(path, sid, profile)
                    if (picture != null) files += picture
                    else missing += SentFile(tr("%s (could not be fetched)", path.substringAfterLast('/').substringAfterLast('\\')))
                }
                if (epoch != chatEpoch || sid != sessionId) return@launch
                val i = items.indexOfFirst { it.key == item.key }
                (items.getOrNull(i) as? UserItem)?.let {
                    items[i] = it.copy(images = files, imagesFetched = true, files = it.files + missing)
                }
            } finally {
                loadingSent.remove(item.key)
            }
        }
    }

    /** Fetches a file Hermes made from the PC, to be saved on the phone. [done] gets null when it could not be fetched. */
    fun fetchForSaving(file: RemoteFile, done: (File?) -> Unit) {
        val sid = sessionId
        val profile = chatProfile
        viewModelScope.launch { done(if (sid == null) null else fetchPicture(file.path, sid, profile, fresh = true)) }
    }

    private fun fetchMedia(item: AssistantItem, fresh: Boolean = false) {
        val paths = mediaPaths(item.text)
        val sid = sessionId
        if (paths.isEmpty() || sid == null) return
        val profile = chatProfile
        viewModelScope.launch {
            val pictures = ArrayList<File>()
            val audio = ArrayList<File>()
            val files = ArrayList<String>()
            val downloads = ArrayList<RemoteFile>()
            val videos = ArrayList<File>()
            val pages = ArrayList<File>()
            fun nameOf(path: String) = path.substringAfterLast('/').substringAfterLast('\\').substringBefore('?').ifEmpty { path }
            // A video takes a while to come from the PC. The answer says what is on its way,
            // unless everything is here within a moment, as it is for files fetched before.
            val notice = launch {
                kotlinx.coroutines.delay(700)
                val waiting = paths.map { nameOf(it) }.filter { PICTURE.containsMatchIn(it) || PAGE.containsMatchIn(it) || VIDEO.containsMatchIn(it) || AUDIO.containsMatchIn(it) }
                val at = items.indexOfFirst { it.key == item.key }
                if (at >= 0 && waiting.isNotEmpty()) (items[at] as? AssistantItem)?.let { now ->
                    if (now.pictures.isEmpty() && now.videos.isEmpty() && now.audio.isEmpty() && now.pages.isEmpty()) {
                        items[at] = now.copy(files = waiting.map { tr("%s (being fetched)", it) })
                    }
                }
            }
            for (path in paths) {
                val name = nameOf(path)
                val web = path.startsWith("https://")
                val page = !web && PAGE.containsMatchIn(name)
                val video = !web && VIDEO.containsMatchIn(name)
                val picture = web || PICTURE.containsMatchIn(name) // a picture from the web often has no ending to tell by
                if (!picture && !page && !video && !AUDIO.containsMatchIn(name)) {
                    downloads += RemoteFile(name, path)
                    continue
                }
                val got = if (web) fetchFromWeb(path) else fetchPicture(path, sid, profile, fresh)
                when {
                    got == null -> files += if (path in absent) tr("%s (there is no such file on the PC)", name) else tr("%s (could not be fetched)", name)
                    page -> pages += got
                    video -> videos += got
                    picture -> pictures += got
                    else -> audio += got
                }
            }
            notice.cancel()
            val i = items.indexOfFirst { it.key == item.key }
            if (i >= 0) (items[i] as? AssistantItem)?.let { items[i] = it.copy(pictures = pictures, audio = audio, files = files, downloads = downloads, videos = videos, pages = pages) }
            if (audio.isNotEmpty()) {
                lastClips = audio
                clipsUnheard = true
                if (talkOn && autoPlayClips) playClipsInTalk(audio)
            }
        }
    }

    // ---- audio clips from Hermes during a hands-free conversation ----
    //
    // Hermes sometimes answers with a recording, for example something to listen to and repeat.
    // In a conversation nobody is looking at the screen to tap "play", so the clip is played by
    // itself, after Hermes has finished speaking the answer. It can be interrupted like speech,
    // and asked for again by voice.

    /** Whether clips are played by themselves during a hands-free conversation. */
    var autoPlayClips by mutableStateOf(prefs.getBoolean("auto_play_clips", true))

    fun changeAutoPlayClips(on: Boolean) {
        autoPlayClips = on
        prefs.edit().putBoolean("auto_play_clips", on).apply()
    }

    /** The clips of the newest answer that had any: what "play it" means. */
    private var lastClips: List<File> = emptyList()
    private var clipsUnheard = false // the last clips arrived but were not played to their end
    private val clipQueue = ArrayDeque<File>()
    private var talkClip: File? = null // the clip being played as part of the conversation

    private fun playClipsInTalk(files: List<File>) {
        if (!talkOn || files.isEmpty()) return
        clipQueue.clear()
        clipQueue.addAll(files)
        // While Hermes still speaks, the clips wait: they start when the speech has ended.
        if (!audio.isPlaying && talkClip == null && !streaming) nextTalkClip()
    }

    private fun nextTalkClip() {
        val file = clipQueue.removeFirstOrNull()
        if (file == null || !talkOn) {
            if (file == null && talkClip != null) clipsUnheard = false // the last one played to its end
            talkClip = null
            if (talkOn) {
                saidUntil = SystemClock.elapsedRealtime()
                Link.listenLoud(false, keep = echoFree)
                audio.muted = false
                if (talkPhase == Talk.Speaking) talkPhase = Talk.Listening
            }
            return
        }
        if (!file.exists()) {
            nextTalkClip()
            return
        }
        try {
            player?.let { p -> runCatching { p.stop() }; p.release() }
            player = MediaPlayer().apply {
                if (audio.callMode) {
                    setAudioAttributes(
                        android.media.AudioAttributes.Builder().setUsage(android.media.AudioAttributes.USAGE_VOICE_COMMUNICATION)
                            .setContentType(android.media.AudioAttributes.CONTENT_TYPE_SPEECH).build(),
                    )
                }
                setDataSource(file.absolutePath)
                setOnCompletionListener { viewModelScope.launch { if (talkClip == file) nextTalkClip() } }
                prepare()
                start()
            }
            talkClip = file
            speakingKey = "clip:" + file.absolutePath
            talkPhase = Talk.Speaking
            Link.listenLoud(true)
            // The phone's echo removal covers everything the loudspeaker plays, so the microphone
            // may stay open on a phone that was found clean. Otherwise it is closed for the clip.
            talkByVoice = voiceInterrupt && ((echoFree && prefs.getBoolean("echo_clean", false)) || audio.headset())
            audio.muted = !talkByVoice
            vlog("playing an audio clip from Hermes")
        } catch (e: Exception) {
            talkClip = null
            nextTalkClip()
        }
    }

    /** Stops a clip that plays as part of the conversation and forgets the ones waiting. */
    private fun stopTalkClips() {
        clipQueue.clear()
        if (talkClip == null) return
        talkClip = null
        speakingKey = null
        player?.let { p -> runCatching { p.stop() }; p.release() }
        player = null
    }

    /** "Play it", "включи аудио" and the like: the user asks for the last clip, not Hermes for an answer. */
    private fun isPlayCommand(heard: String): Boolean {
        if (lastClips.isEmpty()) return false
        val plain = heard.lowercase().filter { it.isLetterOrDigit() || it == ' ' || it == '\'' }.trim()
        if (plain.isEmpty() || words(plain).size > 6) return false
        if (PLAY_COMMANDS.any { plain.contains(it) }) return true
        // Speech recognition often hears a short "play it" as "plate", "played" or just "play".
        // While a clip has not been heard yet, that is close enough.
        return clipsUnheard && words(plain).size <= 3 && PLAY_MISHEARD.any { plain.startsWith(it) }
    }

    /** Whether a phrase is a request to stop and nothing else, such as "А, стоп, стоп." or "Stop, thank you." */
    private fun onlyAsksToStop(heard: String): Boolean {
        val said = spacedWords(heard.lowercase().map { if (it.isLetter() || it == ' ' || it == '\'') it else ' ' }.joinToString(""))
        if (said.isEmpty() || said.size > 6 || !asksToStop(heard)) return false
        return said.all { w -> w in STOP_WORDS || w in STOP_COMPANY || w in FILLERS || STOP_STEMS.any { w.startsWith(it) } }
    }

    /** A request to stop and nothing else, made with a plain word for stopping: "Stop.", "Стоп, хватит." */
    private fun firmlyAsksToStop(heard: String): Boolean {
        if (!onlyAsksToStop(heard)) return false
        val said = spacedWords(heard.lowercase().map { if (it.isLetter() || it == ' ') it else ' ' }.joinToString(""))
        return said.any { w -> w in STOP_FIRM || STOP_STEMS.any { w.startsWith(it) } } || heard.any { it == '停' }
    }

    /** Words people say while they listen or think, which ask for nothing. */
    private fun isFiller(heard: String): Boolean {
        val said = spacedWords(heard.lowercase().map { if (it.isLetter() || it == ' ') it else ' ' }.joinToString(""))
        return said.size <= 3 && said.all { it in FILLERS }
    }

    private fun enc(s: String) = URLEncoder.encode(s, "UTF-8")

    // ---- pictures going to the PC ----

    fun newCameraFile(): File = File(File(ctx.cacheDir, "camera").apply { mkdirs() }, "photo-${System.currentTimeMillis()}.jpg")

    fun addPicture(uri: Uri) {
        viewModelScope.launch {
            val f = withContext(Dispatchers.IO) { runCatching { shrink(uri) }.getOrNull() }
            if (f == null) message = tr("This picture could not be read.") else if (pendingImages.size < 6) pendingImages += f
        }
    }

    fun addPicture(file: File) = addPicture(Uri.fromFile(file))

    // ---- files going to the PC ----

    /**
     * Takes a file the user picked. A picture goes the way of pictures, so that the model sees it.
     * Anything else is copied into the app under its own name and sent as it is.
     */
    fun addFile(uri: Uri) {
        viewModelScope.launch {
            val kind = runCatching { ctx.contentResolver.getType(uri) }.getOrNull().orEmpty()
            if (kind.startsWith("image/") && kind != "image/svg+xml") {
                addPicture(uri)
                return@launch
            }
            val f = withContext(Dispatchers.IO) { runCatching { copyIn(uri, kind) }.getOrNull() }
            when {
                f == null -> message = tr("This file could not be read.")
                f.size > MAX_FILE -> {
                    f.file.parentFile?.deleteRecursively()
                    message = tr("The file is larger than 100 MB.")
                }
                pendingFiles.size >= 6 -> {
                    f.file.parentFile?.deleteRecursively()
                    message = tr("No more than 6 files go with one message.")
                }
                else -> pendingFiles += f
            }
        }
    }

    fun removePendingFile(f: PendingFile) {
        pendingFiles.remove(f)
        f.file.parentFile?.deleteRecursively()
    }

    private fun dropPendingFiles() {
        pendingFiles.toList().forEach { it.file.parentFile?.deleteRecursively() }
        pendingFiles.clear()
    }

    private fun copyIn(uri: Uri, kind: String): PendingFile {
        var name = ""
        ctx.contentResolver.query(uri, arrayOf(android.provider.OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) name = c.getString(0).orEmpty()
        }
        name = name.replace(Regex("[\\\\/:*?\"<>|\\p{Cntrl}]"), "_").trim().takeLast(120).ifEmpty { "file" }
        val dir = File(File(ctx.cacheDir, "outgoing"), UUID.randomUUID().toString()).apply { mkdirs() }
        val dest = File(dir, name)
        var total = 0L
        ctx.contentResolver.openInputStream(uri)!!.use { input ->
            dest.outputStream().use { out ->
                val buf = ByteArray(1 shl 16)
                while (total <= MAX_FILE) { // a file that is too large is refused anyway: the rest is not copied
                    val n = input.read(buf)
                    if (n < 0) break
                    out.write(buf, 0, n)
                    total += n
                }
            }
        }
        return PendingFile(dest, name, total, kind)
    }

    /** Phone photos are far larger than a vision model needs. Shrinking keeps uploads quick on mobile data. */
    private fun shrink(uri: Uri): File {
        val resolver = ctx.contentResolver
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        resolver.openInputStream(uri).use { BitmapFactory.decodeStream(it, null, bounds) }
        val longest = maxOf(bounds.outWidth, bounds.outHeight)
        if (longest <= 0) error("not a picture")
        var sample = 1
        while (longest / (sample * 2) >= MAX_SIDE) sample *= 2
        val opts = BitmapFactory.Options().apply { inSampleSize = sample }
        var bmp = resolver.openInputStream(uri).use { BitmapFactory.decodeStream(it, null, opts) } ?: error("not a picture")
        val scale = MAX_SIDE.toFloat() / maxOf(bmp.width, bmp.height)
        val rotation = runCatching {
            resolver.openInputStream(uri).use { android.media.ExifInterface(it!!).getAttributeInt("Orientation", 1) }
        }.getOrDefault(1).let { if (it == 6) 90f else if (it == 3) 180f else if (it == 8) 270f else 0f }
        if (scale < 1f || rotation != 0f) {
            val m = Matrix()
            if (scale < 1f) m.postScale(scale, scale)
            if (rotation != 0f) m.postRotate(rotation)
            bmp = Bitmap.createBitmap(bmp, 0, 0, bmp.width, bmp.height, m, true)
        }
        val out = File(kept("outgoing"), "picture-${System.currentTimeMillis()}-${counter++}.jpg")
        FileOutputStream(out).use { bmp.compress(Bitmap.CompressFormat.JPEG, 88, it) }
        return out
    }

    // ---- voice ----

    fun startRecording() {
        if (recording || transcribing) return
        if (!maySend()) return
        stopSpeaking()
        val file = File(ctx.cacheDir, "voice-message.m4a")
        try {
            @Suppress("DEPRECATION")
            val r = if (Build.VERSION.SDK_INT >= 31) MediaRecorder(ctx) else MediaRecorder()
            r.setAudioSource(MediaRecorder.AudioSource.MIC)
            r.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
            r.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
            r.setAudioChannels(1)
            r.setAudioSamplingRate(16000)
            r.setAudioEncodingBitRate(48000)
            r.setOutputFile(file.absolutePath)
            r.prepare()
            r.start()
            recorder = r
            recordingFile = file
            recordingSince = SystemClock.elapsedRealtime()
            recording = true
        } catch (e: Exception) {
            recorder = null
            message = tr("The microphone could not be started.")
        }
    }

    /** Ends the recording. With [send] the words go to Hermes; without, the recording is thrown away. */
    fun stopRecording(send: Boolean) {
        val r = recorder ?: return
        recorder = null
        recording = false
        val long = SystemClock.elapsedRealtime() - recordingSince > 500
        val ok = runCatching { r.stop() }.isSuccess
        r.release()
        val file = recordingFile ?: return
        if (!send || !ok || !long) {
            if (send) message = tr("Hold on a little longer to record.")
            return
        }
        transcribing = true
        viewModelScope.launch {
            try {
                val text = Link.transcribe(file, "audio/mp4")
                if (text.isBlank()) message = tr("I did not catch that.") else send(text, voice = true)
            } catch (e: Exception) {
                message = tr("Voice not understood: %s", e.message)
            }
            transcribing = false
        }
    }

    // ---- hands-free conversation ----

    /**
     * Development switches, read from a file a developer can put on the phone over USB:
     * files/voice-tuning.json, for example {"capture_dir":"...","echo_delay_ms":120}. Absent in normal use.
     */
    private fun tuning(): JSONObject? = runCatching {
        JSONObject(File(ctx.filesDir, "voice-tuning.json").readText())
    }.getOrNull()

    private val recordingForTuning get() = tuning()?.has("capture_dir") == true

    /** The microphone was found to hear the loudspeaker after all. Measured anew in every conversation. */
    private var echoLeaks = false

    private val echoFree get() = audio.micSource.startsWith("communication") && !echoLeaks

    private fun listenOptions(): JSONObject {
        // The app's own echo canceller stays off: measured on a real phone, the loudspeaker changes
        // the sound too much for it, while the phone's own echo removal works well.
        val o = JSONObject().put("echo_off", true).put("echo_free", echoFree)
        if (fastRecognition || realtimeTalk) {
            o.put("fast_stt", !fishTalk || fastRecognition).put("language", speechLanguage)
            if (fishTalk) o.put("realtime1", true)
            if (realtimeTalk) o.put("realtime", true)
            if (turnGap == 800) o.put("phrase_gap_ms", 340)
        }
        tuning()?.let { t -> t.keys().forEach { o.put(it, t.get(it)) } }
        return o
    }

    /** Starts listening without a button. The screen has made sure the microphone may be used. */
    fun startTalk() {
        if (talkOn) return
        if (!maySend()) return
        dropSuggestions()
        stopSpeaking()
        audio.enterConversation()
        pickMic()
        // A conversation that was ended while the microphone was closed for an answer must not
        // leave it closed: the next conversation would hear nothing at all.
        audio.muted = false
        val recording = diagRecord && Diag.start(ctx, diagInfo())
        if (!audio.startListening(16000)) {
            Diag.stop()
            audio.leaveConversation()
            message = tr("The microphone could not be started.")
            return
        }
        talkOn = true
        realtimeTalk = realtime && !speakOnPhone
        fishTalk = realtimeTalk && fishVoice && fishAvailable && chatKind == ChatKind.Raw
        if (fishTalk) {
            fishWarm = viewModelScope.launch {
                runCatching { Link.post("/caduceus/realtime1/start", JSONObject()) }
                    .onFailure { if (fishTalk) message = tr("Realtime1-Mini is unavailable. Local fallback will be tried.") }
            }
        }
        if (recording) items += NoticeItem(key(), tr("This conversation is being recorded for diagnosis. You can switch that off in the settings."))
        // What the phone's own voice plays cannot be measured the way Hermes's voice is, so with it
        // the microphone stays open only on a phone that was found clean before.
        echoLeaks = !audio.callMode && speakOnPhone && !prefs.getBoolean("echo_clean", false)
        talkPhase = Talk.Listening
        talkHeard = ""
        carry = ""
        wordlessHolds = 0
        wakeModel()
        Link.listenStart(turnGap, listenOptions())
        // Quick answers matter more than deep ones while talking. The level comes back when the conversation ends.
        if (thinking != "none") {
            thinkingBeforeTalk = thinking
            changeThinking("none", remember = false)
        }
        pendingQuestion?.let { readQuestion(it) } ?: warmUp()
    }

    /** Chooses the microphone for the sound path the conversation has now. */
    private fun pickMic() {
        // To be interrupted by voice, the app must not hear itself. The phone's "voice communication"
        // microphone takes care of that: the phone knows exactly what its loudspeaker plays.
        audio.micSource = tuning()?.optString("mic_source", "").orEmpty().ifEmpty { if (voiceInterrupt) "communication" else "recognition" }
        if (audio.callMode) audio.micSource = "communication"
    }

    private var following: kotlinx.coroutines.Job? = null

    /**
     * A car or a headset connected, or went away, while a conversation runs. The conversation moves
     * over to the Bluetooth hands-free connection, or back from it: when it started the car was
     * not there yet, and on the music connection the phone's microphone hears the car's loudspeakers.
     */
    private fun followDevices() {
        if (!talkOn) return
        following?.cancel()
        following = viewModelScope.launch {
            kotlinx.coroutines.delay(1500) // a car brings its connections one after another
            // Not in the middle of an answer or of a phrase: an answer keeps the sound path it began with.
            while (talkOn && (talkPhase != Talk.Listening || audio.isPlaying)) kotlinx.coroutines.delay(300)
            if (!talkOn || (btHandsFree && audio.handsFreeThere()) == audio.callMode) return@launch
            Link.listenStop()
            audio.stopListening()
            audio.leaveConversation()
            audio.enterConversation()
            pickMic()
            audio.muted = false
            if (!audio.startListening(16000)) {
                endTalk()
                message = tr("The microphone could not be started.")
                return@launch
            }
            echoLeaks = !audio.callMode && speakOnPhone && !prefs.getBoolean("echo_clean", false)
            Link.listenStart(turnGap, listenOptions())
            if (Diag.on) Diag.log("the conversation moved: Bluetooth hands-free in use: ${audio.callMode}; " + audio.route())
        }
    }

    fun endTalk() {
        if (!talkOn) return
        talkOn = false
        if (fishTalk) {
            fishTalk = false
            fishWarm?.cancel()
            fishWarm = null
            val pc = pcId
            viewModelScope.launch {
                if (pcId == pc && !fishTalk) runCatching { Link.post("/caduceus/realtime1/stop", JSONObject()) }
            }
        }
        following?.cancel()
        deciding = false
        Link.listenStop()
        Link.speakStop()
        if (realtimeTalk) {
            realtimeTalk = false
            applySpeechSettings()
        }
        audio.stopListening()
        audio.stopPlaying()
        stopTalkClips()
        audio.leaveConversation()
        audio.muted = false
        forgetUnheard()
        Diag.stop()
        refreshDiag()
        streaming = false
        talkHeard = ""
        thinkingBeforeTalk?.let { changeThinking(it, remember = false) }
        thinkingBeforeTalk = null
    }

    /** The user spoke while Hermes was answering. */
    /** The user tapped the conversation panel: Hermes stops talking, or stops working on the answer. */
    fun tapInterrupt() {
        if (talkOn && pendingQuestion != null) {
            if (pendingQuestion?.sending == false) {
                stopQuestionSpeech()
                talkPhase = Talk.Choosing
            }
            return
        }
        if (!talkOn || (talkPhase != Talk.Speaking && talkPhase != Talk.Thinking)) return
        rememberUnheard()
        deciding = false
        saidUntil = SystemClock.elapsedRealtime()
        Link.speakStop()
        audio.stopPlaying()
        stopTalkClips()
        Link.listenLoud(false)
        audio.muted = false
        streaming = false
        if (busy) stop()
        talkPhase = Talk.Listening
    }

    /** It was only the phone's own voice: carry on speaking where it stopped. */
    private fun carryOn() {
        deciding = false
        talkHeard = ""
        if (audio.isPlaying || talkClip != null) {
            talkPhase = Talk.Speaking
            // Off and on again makes the listener forget what it half heard and ignore the next moment.
            if (!echoFree) {
                Link.listenLoud(false, keep = true)
                Link.listenLoud(true)
            }
            audio.resumePlaying()
            if (talkClip != null) runCatching { player?.start() }
        } else {
            talkPhase = Talk.Listening
        }
    }

    private fun interrupt() {
        rememberUnheard()
        val waiting = talkPhase == Talk.Thinking && !deciding
        deciding = false
        saidUntil = SystemClock.elapsedRealtime()
        Link.speakStop()
        audio.stopPlaying()
        stopTalkClips()
        Link.listenLoud(false, keep = true) // the words that cut in are the start of the next turn
        audio.muted = false
        streaming = false
        // Cut off before a word was spoken: the user was not finished, so the new words continue the old ones.
        if (waiting && lastSpoken.isNotEmpty()) {
            carry = lastSpoken
            takeBack()
        } else if (busy) {
            stop()
        }
    }

    private var levelPeak = 0.0
    private var levelLogged = 0L

    /**
     * The words of a sentence, for counting and comparing. Chinese and Japanese are written without
     * spaces, so there every character counts as a word.
     */
    private fun words(s: String): List<String> = spacedWords(s).flatMap { w ->
        if (w.any { Character.UnicodeScript.of(it.code) in UNSPACED }) w.map { it.toString() } else listOf(w)
    }

    private fun spacedWords(s: String) = Regex("[\\p{L}\\p{N}]+").findAll(s.lowercase()).map { it.value }.toList()

    /**
     * True when what the microphone "heard" is the app's own voice coming back from the loudspeaker:
     * it arrives right after Hermes spoke and consists of words Hermes just said.
     */
    private fun isEcho(heard: String): Boolean {
        val recent = deciding || audio.isPlaying || SystemClock.elapsedRealtime() - saidUntil < 5000
        val spoken = saidText + " " + (items.lastOrNull { it is AssistantItem } as AssistantItem?)?.text.orEmpty()
        if (!recent || spoken.isBlank()) return false
        val h = words(heard)
        if (h.isEmpty()) return true
        // With the echo removed by the phone, a word or two is the user cutting in, even when Hermes
        // happened to say the same word. Only a longer run of the same words is the app hearing itself.
        if (echoFree && h.size < 3) return false
        val said = words(spoken).toSet()
        return h.count { it in said } >= (h.size * 7 + 9) / 10
    }

    private fun onVoice(e: JSONObject) {
        // A trace for tuning, readable over USB only. It records what happened and when, never the words.
        if (e.str("e") == "level") {
            levelPeak = maxOf(levelPeak, e.optDouble("v", 0.0))
            val now = SystemClock.elapsedRealtime()
            if (now - levelLogged > 1000) {
                vlog("level peak=%.3f phase=%s".format(levelPeak, if (talkOn) talkPhase.name else "off"))
                levelPeak = 0.0
                levelLogged = now
            }
        } else {
            vlog("${e.str("t")}/${e.str("e")} phase=${if (talkOn) talkPhase.name else "off"} chars=${e.str("text").length} wait_ms=${e.optInt("wait_ms")} ${e.optInt("first_bytes")} ${e.optLong("samples")}")
        }
        when (e.str("t")) {
            "speech" -> when (e.str("e")) {
                "start" -> {
                    streamHeard = true
                    unheard = null
                    if (Diag.on) viewModelScope.launch {
                        kotlinx.coroutines.delay(600) // by then the phone knows where this sound is going
                        Diag.log("speech begins; " + audio.route())
                    }
                    talkClip?.let { early -> // the clip arrived before the first word: it goes after the speech
                        val waiting = listOf(early) + clipQueue
                        stopTalkClips()
                        clipQueue.addAll(waiting)
                    }
                    if (talkOn) {
                        talkPhase = Talk.Speaking
                        Link.listenLoud(true)
                        // Never let the phone select one of the options it is reading aloud.
                        talkByVoice = pendingQuestion == null && voiceInterrupt && (echoFree || audio.headset())
                        audio.muted = !talkByVoice && !recordingForTuning
                    }
                    audio.play(e.optInt("rate", 24000), conversation = talkOn) {
                        viewModelScope.launch {
                            saidUntil = SystemClock.elapsedRealtime()
                            if (talkOn && clipQueue.isNotEmpty()) {
                                nextTalkClip() // Hermes also sent a recording: it follows the spoken answer
                            } else {
                                Link.listenLoud(false, keep = echoFree) // with echo removed, words spoken right at the end count
                                audio.muted = false
                                if (talkOn && talkPhase == Talk.Speaking) talkPhase = if (pendingQuestion != null) Talk.Choosing else Talk.Listening
                            }
                        }
                    }
                }
                "end" -> {
                    audio.endPlaying()
                    readUnheard() // an end without a start: there was nothing to play
                    // An answer of nothing but a smiley has no sound at all. The conversation goes on listening.
                    if (talkOn && !busy && !audio.isPlaying && talkPhase == Talk.Thinking) talkPhase = Talk.Listening
                }
                "locked_error" -> {
                    // The text still arrives. Do not retry the whole answer
                    // through a different voice if the first piece failed.
                    streamHeard = true
                    unheard = null
                    audio.endPlaying()
                    message = tr("The selected PC voice could not continue. Try reading the reply again.")
                    if (talkOn && !audio.isPlaying && !busy) talkPhase = Talk.Listening
                }
                "error", "fallback" -> {
                    audio.endPlaying()
                    readUnheard()
                    if (talkOn && !audio.isPlaying && (talkPhase == Talk.Speaking || (talkPhase == Talk.Thinking && !busy))) talkPhase = Talk.Listening
                }
            }
            "wake" -> onWake(e)
            "suggest" -> onSuggest(e)
            "voice" -> if (talkOn) when (e.str("e")) {
                "realtime1_fallback" -> message = tr("Realtime1-Mini is unavailable. Using the local chat model.")
                "recognizer_error" -> {
                    endTalk()
                    message = tr("Fast recognition is unavailable. Check the PC or turn it off in Voice settings.")
                }
                "level" -> {
                    talkLevel = e.optDouble("v", 0.0).toFloat()
                    // Loudness alone never ends an answer. It used to: sound that went on while the
                    // speech was held counted as somebody talking, and the answer was dropped
                    // without waiting for the words. In recordings from a car and from a room with
                    // another voice in it, that dropped answer after answer that nobody had asked
                    // to stop, a few words in. The answer now stays held while the sound lasts and
                    // goes on when no words come out of it; only words stop it.
                }
                "echo" -> {
                    vlog("microphone hears the loudspeaker: ${e.optBoolean("leaks")} ratio=${e.optDouble("ratio")}")
                    // One loud start may be somebody talking over the answer; only two in a row are
                    // taken as the phone hearing itself. Until then the microphone is closed just
                    // for this one answer, to be safe.
                    if (!e.optBoolean("leaks")) {
                        if (!audio.callMode) prefs.edit().putBoolean("echo_clean", true).apply()
                    } else if (e.optBoolean("confirmed")) {
                        if (!audio.callMode) prefs.edit().putBoolean("echo_clean", false).apply()
                        echoLeaks = true
                    }
                    if (e.optBoolean("leaks")) {
                        if (talkPhase == Talk.Speaking) {
                            talkByVoice = voiceInterrupt && audio.headset()
                            audio.muted = !talkByVoice && !recordingForTuning
                        }
                    }
                }
                "speech" -> {
                    if (soundSince == 0L) soundSince = System.currentTimeMillis()
                    if (talkPhase == Talk.Speaking && (audio.isPlaying || talkClip != null)) {
                        if (deciding) return // already held: a sound alone decides nothing, the words will
                        if (noisyPlace) {
                            // In a car, or where sounds without words kept holding the answer up,
                            // the answer goes on through sounds, and only words stop it. Measured in
                            // a car: there is a sound every few seconds, and holding the answer for
                            // each, or stopping it because the sound went on, left stories unread.
                            vlog("sound over the answer: not held, waiting for words")
                            return
                        }
                        // Hold the speech and listen. What was heard decides whether it stops for good.
                        deciding = true
                        heldAt = SystemClock.elapsedRealtime()
                        heldLoud = 0
                        audio.pausePlaying()
                        if (talkClip != null) runCatching { player?.pause() }
                        talkPhase = Talk.Hearing
                    } else if (talkPhase == Talk.Thinking) {
                        // Hermes is working on the question. A sound is not a reason to start that
                        // work again: only more words are, and they are dealt with when they arrive.
                    } else {
                        talkPhase = Talk.Hearing
                    }
                }
                "faint" -> vlog("a sound too quiet to be the speaker, not looked up: level " + e.optInt("level") + ", the speaker's usual " + e.optInt("usual"))
                "preview" -> if (realtimeTalk && talkPhase == Talk.Hearing && !deciding) {
                    talkHeard = listOf(carry, e.str("text")).filter { it.isNotBlank() }.joinToString(" ")
                }
                "partial" -> {
                    if (pendingQuestion != null) {
                        talkHeard = e.str("text")
                        return
                    }
                    if (Diag.on) Diag.log("hearing so far: " + e.str("text"))
                    if (deciding || (noisyPlace && talkPhase == Talk.Speaking && (audio.isPlaying || talkClip != null))) {
                        if (isEcho(e.str("text"))) return
                        if (noisyPlace && words(e.str("text")).size <= 2 && !asksToStop(e.str("text"))) return // the finished phrase decides
                        interrupt() // real words from the user: Hermes stops for good
                        cutIn = true
                        wordlessHolds = 0
                        talkPhase = Talk.Hearing
                    }
                    if (talkPhase == Talk.Thinking && isFiller(e.str("text"))) return
                    talkHeard = listOf(carry, e.str("text")).filter { it.isNotBlank() }.joinToString(" ")
                }
                "quiet" -> if (deciding) {
                    soundSince = 0L
                    cutIn = false
                    wordlessHolds++
                    vlog("no words in that sound: the answer goes on (" + wordlessHolds + ")")
                    carryOn()
                } else if (carry.isNotBlank()) {
                    // A message was taken back, but nothing understandable followed: send it after all.
                    val text = carry
                    carry = ""
                    talkPhase = Talk.Thinking
                    send(text, voice = true)
                } else if (talkPhase == Talk.Hearing) {
                    soundSince = 0L
                    cutIn = false
                    talkPhase = if (pendingQuestion != null) Talk.Choosing else Talk.Listening
                } else {
                    soundSince = 0L
                }
                "turn" -> {
                    if (Diag.on) Diag.log("heard, phrase finished: " + e.str("text"))
                    // Turning speech into text takes seconds, more while the model is busy. What
                    // counts is when the words were said.
                    val saidAt = if (soundSince > 0L) soundSince else System.currentTimeMillis()
                    soundSince = 0L
                    // This is an answer to a live question, never a continuation
                    // of the request that opened it. Do not cancel that request.
                    pendingQuestion?.let { q ->
                        spokenChoice(q, e.str("text"))
                        return
                    }
                    if (isEcho(e.str("text"))) {
                        vlog("dropped as the app's own echo")
                        if (deciding) {
                            wordlessHolds++
                            carryOn()
                        } else {
                            talkHeard = ""
                            if (talkPhase == Talk.Hearing) talkPhase = if (audio.isPlaying) Talk.Speaking else Talk.Listening
                        }
                        return
                    }
                    // "Mm-hmm" while Hermes is still working on the question is not more of the
                    // question. The work goes on undisturbed.
                    if (talkPhase == Talk.Thinking && busy && !deciding && isFiller(e.str("text"))) {
                        vlog("only a filler word while Hermes works: ignored")
                        talkHeard = ""
                        return
                    }
                    // "Stop" while Hermes is still working: the work is stopped, as the stop button
                    // does. Nothing is sent. Only a plain word for stopping counts here, not "thanks"
                    // or "okay", which speech recognition also makes out of a rustle.
                    if (talkPhase == Talk.Thinking && busy && !deciding && firmlyAsksToStop(e.str("text"))) {
                        vlog("asked to stop while Hermes works: the work is stopped")
                        talkHeard = ""
                        carry = ""
                        Link.speakStop()
                        streaming = false
                        stop()
                        talkPhase = Talk.Listening
                        return
                    }
                    val overAnswer = deciding || (noisyPlace && talkPhase == Talk.Speaking && (audio.isPlaying || talkClip != null))
                    // In a car, or wherever sounds without words keep coming, speech recognition now
                    // and then makes a word or two out of noise or out of a rest of the app's own
                    // voice. Measured in a car: such a phrase is no louder than a real "stop", so
                    // only its words tell them apart. There, a word or two stops Hermes only when it
                    // is a word people say to stop somebody.
                    if (overAnswer && !cutIn && noisyPlace && carry.isBlank() && words(e.str("text")).size <= 2 && !asksToStop(e.str("text"))) {
                        vlog("a word or two over the answer that does not ask to stop: taken for noise")
                        wordlessHolds++
                        if (deciding) carryOn() else talkHeard = ""
                        return
                    }
                    if (overAnswer) {
                        interrupt()
                        cutIn = true
                        wordlessHolds = 0
                    }
                    // A word or two spoken over Hermes means "stop", whatever the word was: words spoken
                    // over the loudspeaker arrive clipped and are often misheard. Hermes falls silent and
                    // listens, and nothing is sent.
                    if (cutIn && carry.isBlank() && unheardRest.isNotBlank() && asksToGoOn(e.str("text"))) {
                        // The answer was held for these words, and they ask for it to go on.
                        vlog("asked to go on over the answer: reading on, " + unheardRest.length + " letters")
                        cutIn = false
                        talkHeard = ""
                        readOn()
                        return
                    }
                    if (cutIn && carry.isBlank() && (words(e.str("text")).size <= 2 || onlyAsksToStop(e.str("text")))) {
                        vlog("short cut-in: stopped and listening")
                        cutIn = false
                        talkHeard = ""
                        talkPhase = Talk.Listening
                        return
                    }
                    cutIn = false
                    // A phrase that began before Hermes started to speak and arrives while it speaks
                    // was not said over the answer, so the answer was not paused for it. Long after
                    // the question it is not the rest of the question either: it is the room, or
                    // speech recognition making words out of a rustle. The answer is read on.
                    if (!overAnswer && talkPhase == Talk.Speaking && audio.isPlaying && saidAt - askedAt > CONTINUE_WITHIN_MS) {
                        vlog("words from before the answer began, long after the question: ignored")
                        talkHeard = ""
                        return
                    }
                    // More words arrived while Hermes was still working on the earlier ones and had not
                    // said anything yet: they belong together, so the earlier message is taken back.
                    if (talkPhase == Talk.Thinking && busy && carry.isBlank() && lastSpoken.isNotEmpty()) {
                        // Only a few seconds after the question: later, the user is no longer finishing
                        // it. Somebody is talking in the room, and Hermes's work is left alone.
                        if (saidAt - turnStarted > CONTINUE_WITHIN_MS) {
                            vlog("words long after the question, while Hermes works: ignored")
                            talkHeard = ""
                            return
                        }
                        carry = lastSpoken
                        takeBack()
                    }
                    val audioId = if (fishTalk) e.str("audio_id") else ""
                    val text = if (audioId.isNotBlank()) e.str("text") else listOf(carry, e.str("text")).filter { it.isNotBlank() }.joinToString(" ")
                    carry = ""
                    talkHeard = ""
                    if (text.isBlank()) {
                        talkPhase = Talk.Listening
                    } else if (unheardRest.isNotBlank() && asksToGoOn(text)) {
                        vlog("asked to go on: reading the rest of the interrupted answer, " + unheardRest.length + " letters")
                        readOn()
                    } else if (isPlayCommand(text)) {
                        vlog("asked by voice for the last audio clip")
                        talkPhase = Talk.Listening
                        playClipsInTalk(lastClips)
                    } else {
                        lastSpoken = text
                        askedAt = System.currentTimeMillis()
                        talkPhase = Talk.Thinking
                        tellIfModelLoads()
                        send(text, voice = true, audioId = audioId)
                    }
                }
            }
        }
    }

    // ---- the voice Hermes speaks with ----

    var voiceProvider by mutableStateOf("")
    var voiceName by mutableStateOf("")
    var voiceBusy by mutableStateOf(false)

    /** The language Hermes expects to hear in voice conversations; "" when it finds out by itself. */
    var speechLanguage by mutableStateOf(prefs.getString(own("stt_language"), "").orEmpty())

    /**
     * Sets the language of voice conversations. Hermes is told which language it will hear, and
     * when its present voice cannot speak that language, it gets one that can.
     */
    fun changeSpeechLanguage(code: String) {
        if (voiceBusy || code == speechLanguage) return
        viewModelScope.launch {
            runCatching { Link.setSpeechLanguage(code) }
                .onSuccess {
                    speechLanguage = code
                    prefs.edit().putString(own("stt_language"), code).apply()
                    val fits = code.isEmpty() || voiceName.contains("Multilingual") || (voiceName.startsWith("$code-") && code != "ru")
                    if (!fits && voiceProvider == "edge") NATIVE_VOICE[code]?.let { changeVoice(it) }
                }
                .onFailure { message = tr("The conversation language could not be changed. %s", it.message.orEmpty()) }
        }
    }

    fun loadVoice() {
        val pc = pcId
        viewModelScope.launch {
            runCatching { Link.voice() }.onSuccess {
                if (pc != pcId) return@onSuccess
                voiceProvider = it.first
                voiceName = it.second
                speechLanguage = it.third
                prefs.edit().putString(own("stt_language"), it.third).apply()
            }
        }
        viewModelScope.launch {
            val info = runCatching { Link.post("/caduceus/voice", JSONObject()) }.getOrNull()
            val legacy = if (info == null) runCatching { Link.localVoice() }.getOrNull() else null
            if (pc != pcId) return@launch
            val langs = info?.optJSONArray("languages")
            val codes = List(langs?.length() ?: 0) { langs!!.getString(it) }
            pcVoice = if (info == null) legacy else info.optBoolean("on") to codes
            synthesisModes = info?.optBoolean("synthesis_modes") == true
            fastRecognitionAvailable = info?.optBoolean("fast_stt") == true
            realtimeAvailable = info?.optBoolean("realtime") == true
            fishAvailable = info?.optBoolean("realtime1") == true
            pcSpeakers = codes.associateWith { code ->
                val names = info?.optJSONObject("profiles")?.optJSONArray(code)
                List(names?.length() ?: 0) { names!!.getString(it) }
            }.filterValues { it.isNotEmpty() }
            pcDefaults = codes.associateWith { info?.optJSONObject("chosen")?.optString(it).orEmpty() }
        }
    }

    /** A sentence to try a voice with, in a language that voice can speak. */
    private fun voiceSample(voice: String): String = when {
        voice.contains("Multilingual") -> tr("Hello. This is how I sound now.")
        voice.startsWith("de-") -> "Hallo. So klinge ich jetzt."
        voice.startsWith("es-") -> "Hola. Así sueno ahora."
        voice.startsWith("fr-") -> "Bonjour. Voici ma voix maintenant."
        voice.startsWith("ru-") -> "Привет. Теперь я звучу так."
        voice.startsWith("uk-") -> "Привіт. Тепер я звучу так."
        voice.startsWith("zh-") -> "你好。这是我现在的声音。"
        else -> "Hello. This is how I sound now."
    }

    /** Changes the voice of Hermes and lets the user hear it. */
    fun changeVoice(name: String) {
        val wanted = name.trim()
        if (wanted.isEmpty() || voiceBusy) return
        voiceBusy = true
        viewModelScope.launch {
            runCatching { Link.setVoice(wanted) }
                .onSuccess {
                    voiceName = wanted
                    if (!talkOn && !busy) {
                        Link.speakStart()
                        Link.speakText(voiceSample(wanted))
                        Link.speakDone()
                    }
                }
                .onFailure { message = tr("The voice could not be changed. %s", it.message.orEmpty()) }
            voiceBusy = false
        }
    }

    fun changeHandsFree(on: Boolean) {
        handsFree = on
        prefs.edit().putBoolean("hands_free", on).apply()
        if (!on) endTalk()
    }

    // ---- diagnostic recordings ----

    /** Whether hands-free conversations are recorded for diagnosis. Off unless the user switches it on. */
    var diagRecord by mutableStateOf(prefs.getBoolean("diag_record", false))
        private set
    var diagCount by mutableStateOf(0)
        private set
    var diagMb by mutableStateOf(0)
        private set
    var diagBusy by mutableStateOf(false)
        private set

    fun changeDiagRecord(on: Boolean) {
        diagRecord = on
        prefs.edit().putBoolean("diag_record", on).apply()
        if (!on) Diag.stop()
        refreshDiag()
    }

    fun refreshDiag() {
        diagCount = Diag.sessions(ctx).size
        diagMb = ((Diag.size(ctx) + 999_999) / 1_000_000).toInt()
    }

    fun deleteDiag() {
        Diag.deleteAll(ctx)
        refreshDiag()
    }

    /** Packs the newest recording into one file and hands it to [done], or null if that failed. */
    fun packLatestDiag(done: (File?) -> Unit) {
        val session = Diag.sessions(ctx).firstOrNull() ?: return done(null)
        diagBusy = true
        viewModelScope.launch {
            val file = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) { Diag.zip(ctx, session) }
            diagBusy = false
            if (file == null) message = tr("The recording could not be packed.")
            done(file)
        }
    }

    /** What a recording says about the phone and the settings it was made with. */
    private fun diagInfo(): String {
        val pack = runCatching { ctx.packageManager.getPackageInfo(ctx.packageName, 0) }.getOrNull()
        return listOf(
            "phone: " + android.os.Build.MANUFACTURER + " " + android.os.Build.MODEL + ", Android " + android.os.Build.VERSION.RELEASE,
            "app: " + pack?.versionName + ", installed " + java.text.SimpleDateFormat("yyyy-MM-dd HH:mm", java.util.Locale.US).format(java.util.Date(pack?.lastUpdateTime ?: 0L)),
            "started: " + java.text.SimpleDateFormat("yyyy-MM-dd HH:mm:ss Z", java.util.Locale.US).format(java.util.Date()),
            "interrupt by speaking: $voiceInterrupt",
            "Bluetooth hands-free wanted: $btHandsFree, in use: ${audio.callMode}",
            "speak with the phone's own voice: $speakOnPhone",
            "a voice from the internet allowed: $onlineVoice",
            "voice of the PC: " + (pcVoice?.let { if (it.first) it.second.joinToString(",") else "none" } ?: "not asked"),
            "phone found free of echo before: " + prefs.getBoolean("echo_clean", false),
            "Hermes's voice: $voiceName ($voiceProvider)",
            "language of voice conversations: " + speechLanguage.ifEmpty { "automatic" },
            "pause that ends a turn: $turnGap ms",
            "listener options: " + listenOptions(),
            "sound: " + audio.route(),
            "",
            "mic.wav is 16000 samples a second. played.wav holds the pieces handed to the loudspeaker one after another;",
            "played.idx says when each piece was handed over: nanoseconds, place in the file, bytes, samples a second.",
            "mic.idx says how many bytes of the microphone had arrived at which nanosecond, and whether the app was listening (0) or not (1).",
        ).joinToString("\n") + "\n"
    }

    fun changeVoiceInterrupt(on: Boolean) {
        voiceInterrupt = on
        prefs.edit().putBoolean("voice_interrupt", on).apply()
    }

    fun changeTurnGap(ms: Int) {
        turnGap = ms
        prefs.edit().putInt("turn_gap", ms).apply()
        if (talkOn) Link.listenStart(ms, listenOptions())
    }

    fun toggleSpeakReplies() {
        speakReplies = !speakReplies
        prefs.edit().putBoolean("speak_replies", speakReplies).apply()
        if (!speakReplies) stopSpeaking()
    }

    /**
     * Sets how hard Hermes thinks, for this chat and for chats started later. In an open chat the
     * change applies from the next message on; an answer that is being written keeps its level.
     */
    fun changeThinking(level: String, remember: Boolean = true) {
        if (level == thinking) return
        val before = thinking
        thinking = level
        if (remember) {
            prefs.edit().putString("thinking", level).apply()
            thinkingBeforeTalk = null // a choice made by hand during a conversation stays
        }
        val sid = sessionId ?: return
        if (chatKind == ChatKind.Raw) return // the model alone is told with each message
        viewModelScope.launch {
            suspend fun send() {
                val r = hermes(
                    "session.mutate",
                    JSONObject().put("session_id", sid).put("request_id", UUID.randomUUID().toString())
                        .put("expected_revision", revision ?: 0L).put("expected_generation", generation ?: 0L)
                        .put("operation", "reasoning")
                        .put("payload", JSONObject().put("effort", if (level.isEmpty()) JSONObject.NULL else level)),
                    60,
                )
                if (!r.isNull("revision")) revision = r.optLong("revision")
                if (!r.isNull("execution_generation")) generation = r.optLong("execution_generation")
            }
            try {
                try {
                    send()
                } catch (e: LinkException) {
                    // The chat changed since we last looked. Hermes says what the counts are now, so try once more.
                    val text = e.message.orEmpty()
                    val rev = Regex("\"revision\":\\s*(\\d+)").find(text)?.groupValues?.get(1)?.toLongOrNull()
                    val gen = Regex("\"execution_generation\":\\s*(\\d+)").find(text)?.groupValues?.get(1)?.toLongOrNull()
                    if (rev == null || gen == null) throw e
                    revision = rev
                    generation = gen
                    send()
                }
            } catch (e: Exception) {
                if (sessionId == sid) thinking = before
                if (remember) prefs.edit().putString("thinking", before).apply()
                message = tr("The thinking level was not changed: %s", e.message)
            }
        }
    }

    fun changeShowTimes(on: Boolean) {
        showTimes = on
        prefs.edit().putBoolean("timestamps", on).apply()
    }

    fun changeSuggest(on: Boolean) {
        suggest = on
        prefs.edit().putBoolean("suggest", on).apply()
        if (!on) dropSuggestions()
    }

    fun changeAutoApprove(on: Boolean) {
        autoApprove = on
        prefs.edit().putBoolean("auto_approve", on).apply()
    }

    fun speak(item: AssistantItem) {
        if (speakingKey == item.key) {
            stopSpeaking()
            return
        }
        stopSpeaking()
        val text = speakable(item.text)
        if (text.isBlank()) return
        speakingKey = item.key
        viewModelScope.launch {
            try {
                // One-shot speech bypasses the streaming queue. Wait for the selected profile.
                applySpeechSettings().join()
                val file = Link.speak(text.take(4000), File(ctx.cacheDir, "speech-${item.key}"))
                if (speakingKey != item.key) return@launch
                player = MediaPlayer().apply {
                    setDataSource(file.absolutePath)
                    setOnCompletionListener { if (speakingKey == item.key) stopSpeaking() }
                    prepare()
                    start()
                }
            } catch (e: Exception) {
                if (speakingKey == item.key) speakingKey = null
                message = tr("Could not read aloud: %s", e.message)
            }
        }
    }

    /** Plays an audio clip Hermes sent, or stops it if it is the one playing. */
    fun playClip(file: File) {
        val key = "clip:" + file.absolutePath
        if (speakingKey == key) {
            stopSpeaking()
            return
        }
        stopSpeaking()
        if (!file.exists()) {
            message = tr("This audio is no longer on the phone. Open the chat again to fetch it.")
            return
        }
        try {
            player = MediaPlayer().apply {
                setDataSource(file.absolutePath)
                setOnCompletionListener { if (speakingKey == key) stopSpeaking() }
                prepare()
                start()
            }
            speakingKey = key
        } catch (e: Exception) {
            message = tr("This audio could not be played.")
        }
    }

    fun clipPlaying(file: File) = speakingKey == "clip:" + file.absolutePath

    fun stopSpeaking() {
        if (audio.isPlaying) {
            Link.speakStop()
            audio.stopPlaying()
        }
        speakingKey = null
        player?.let { p -> runCatching { p.stop() }; p.release() }
        player = null
    }

    /** What is worth reading aloud: no code listings, no markup signs, no file lines. */
    private fun speakable(text: String): String =
        withoutMediaLines(text)
            .replace(Regex("(?s)```.*?```"), " (code omitted) ")
            .let { Maths.plainText(it) } // a formula is read by its signs, not by the commands that set it
            .replace(Regex("[*_#`>|]"), "")
            .filterNot { isPictureSign(it) }
            .replace(Regex("\\s+"), " ").trim()

    // ---- notifications ----

    var notify by mutableStateOf(Background.enabled)
        private set

    fun changeNotify(on: Boolean) {
        Background.enabled = on
        notify = on
    }

    /** True once, the first time a message is sent while notifications are wanted but not yet allowed. */
    fun shouldAskForNotifications(): Boolean {
        if (!Background.enabled || Background.canNotify() || prefs.getBoolean("asked_notifications", false)) return false
        prefs.edit().putBoolean("asked_notifications", true).apply()
        return true
    }

    override fun onCleared() {
        endTalk()
        Background.uiSession = null
        Background.onFinishedElsewhere = null
        stopSpeaking()
        recorder?.let { runCatching { it.stop() }; it.release() }
    }

    companion object {
        private const val MAX_SIDE = 1600

        /** Thinking levels the picker offers, as Hermes names them, with the words shown to the user. */
        /** The voice Hermes is given when a conversation language is chosen that its voice cannot speak. */
        val NATIVE_VOICE = mapOf(
            "en" to "en-US-AriaNeural", "de" to "de-DE-KatjaNeural", "es" to "es-ES-ElviraNeural", "fr" to "fr-FR-DeniseNeural",
            "ru" to "en-US-AvaMultilingualNeural", "uk" to "uk-UA-PolinaNeural", "zh" to "zh-CN-XiaoxiaoNeural",
        ) // Russian: the service refuses about every second sentence with its two Russian voices, measured 2026-11; the multilingual ones speak it reliably

        /** Scripts written without spaces between words. */
        private val UNSPACED = setOf(Character.UnicodeScript.HAN, Character.UnicodeScript.HIRAGANA, Character.UnicodeScript.KATAKANA)

        /** What people say to hear a clip, or to hear it again, in the languages of the app. Lower case, no punctuation. */
        val PLAY_COMMANDS = listOf(
            "play it", "play that", "play the audio", "play audio", "play the clip", "play the recording", "play again", "play it again",
            "включи аудио", "включи запись", "включи ещё раз", "включи еще раз", "проиграй", "воспроизведи", "прослушать ещё раз", "прослушать еще раз",
            "увімкни аудіо", "увімкни запис", "програй", "відтвори",
            "spiel es ab", "spiel das ab", "spiel das audio", "abspielen", "spiel es noch einmal",
            "reprodúcelo", "reproducelo", "reproduce el audio", "reproducir", "pon el audio",
            "joue l'audio", "lis l'audio", "joue le", "rejoue", "relance l'audio",
            "播放", "再放一遍", "再播一遍",
        )

        /** How long after a spoken question more words still count as the rest of that question. */
        const val CONTINUE_WITHIN_MS = 8000L

        /** Words that ask a speaker to stop or to wait, in the languages of the app. */
        val STOP_WORDS = setOf(
            "stop", "wait", "pause", "enough", "quiet", "silence", "thanks", "thank", "okay", "ok", "hey", "hermes", "cancel", "hush", "shh",
            "стоп", "стой", "хватит", "подожди", "погоди", "пауза", "тихо", "спасибо", "достаточно", "замолчи", "молчи", "отмена", "довольно", "гермес", "окей", "ладно",
            "зачекай", "досить", "дякую", "годі", "почекай", "тихіше", "мовчи",
            "stopp", "halt", "warte", "genug", "danke", "ruhe", "still", "abbrechen",
            "para", "alto", "espera", "basta", "gracias", "silencio", "calla", "vale",
            "arrête", "arrete", "attends", "assez", "merci", "tais",
        )

        /** Words that can only mean "stop". "Thanks" and "okay" end an answer too, but are too easily misheard to stop work. */
        val STOP_FIRM = setOf(
            "cancel", "enough", "хватит", "стой", "отмена", "достаточно", "замолчи", "довольно", "досить", "годі",
            "halt", "genug", "abbrechen", "para", "alto", "basta", "assez",
        )

        /** Beginnings that count as well: "stopped", "stopping", "остановись", "подождите". */
        val STOP_STEMS = listOf("stop", "стоп", "останов", "подожд", "помолч", "зупин", "почека", "arrêt", "arret", "espér", "esper")

        /** The name of the second Hermes profile on the PC that clean chats run in. */
        const val CLEAN_PROFILE = "clean"
        const val NO_CLEAN_PROFILE = "Hermes on the PC has no profile named \"clean\", which this kind of chat needs. On the PC run: hermes profile create clean, and then: hermes -p clean model"

        /** The largest file that goes to the PC. Pictures are shrunk before, and are far smaller. */
        const val MAX_FILE = 100L * 1024 * 1024

        /** How the note about an interrupted answer begins. Hermes reads it; the chat does not show it. */
        const val VOICE_NOTE = "[Note from the voice app, not said by the user:"

        /**
         * How a summary begins that Hermes writes in place of the earlier part of a long chat,
         * when the model's memory is nearly full. Hermes stores it as a message of the user.
         */
        const val SUMMARY_NOTE = "[CONTEXT COMPACTION"

        fun isSummary(text: String): Boolean = text.trimStart().startsWith(SUMMARY_NOTE)

        fun withoutVoiceNote(text: String): String =
            if (text.startsWith(VOICE_NOTE)) text.substringAfter("]", "").trimStart() else text

        /** Words that ask a speaker to carry on, in the languages of the app. */
        val GO_ON_WORDS = setOf(
            "continue", "resume", "proceed",
            "продолжай", "продолжи", "продолжим", "дальше", "далее",
            "продовжуй", "продовж", "далі",
            "weiter", "fortfahren",
            "continúa", "continua", "sigue", "continuar", "adelante",
            "continuez", "poursuis", "poursuivez",
        )
        val GO_ON_STEMS = listOf("continu", "продолж", "продовж", "weiterm", "weiterl")
        val GO_ON_PHRASES = listOf("go on", "carry on", "keep going", "go ahead", "давай дальше", "читай дальше", "mach weiter")

        /** Small words that come along with "stop" and add nothing to it. */
        val STOP_COMPANY = setOf("а", "о", "ну", "да", "нет", "всё", "все", "пожалуйста", "oh", "ah", "no", "yes", "please", "you", "it", "that", "thats", "now", "bitte", "por", "favor", "s'il", "plaît")

        val PLAY_MISHEARD = listOf("play", "plate", "plait", "plaid", "blade", "плей", "плэй")

        val FILLERS = setOf(
            "mm", "mmm", "hmm", "hm", "hmmm", "mhm", "mmhmm", "uh", "um", "uhm", "uhhuh", "huh", "ah", "oh", "eh", "er",
            "угу", "ага", "эм", "мм", "ммм", "хм", "хмм", "э", "ээ", "а", "о", "ну",
            "ähm", "äh", "euh", "ben", "嗯", "呃",
        )

        val LEVELS = listOf("" to "Hermes setting", "none" to "Off", "low" to "Low", "medium" to "Medium", "high" to "High")
    }
}
