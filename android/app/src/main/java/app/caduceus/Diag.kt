package app.caduceus

import android.content.Context
import android.os.SystemClock
import java.io.BufferedOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.Writer
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream

/** Writes a line of the voice trace: to the phone's log, and into the diagnostic recording when one runs. */
fun vlog(msg: String) {
    android.util.Log.i("CaduceusVoice", msg)
    Diag.log(msg)
}

/**
 * Diagnostic recordings of hands-free conversations, for finding out why the app hears itself in
 * a particular place, such as a car. They are made only while the user has switched them on.
 *
 * One conversation gives one folder in the app's private storage:
 *
 *   mic.pcm      everything the microphone delivered, 16-bit mono, also while the app was not listening
 *   mic.idx      "bytes nanos muted": how far mic.pcm had got at which moment, twice a second
 *   played.pcm   every sound the app handed to the loudspeaker, 16-bit mono, pieces one after another
 *   played.idx   "nanos offset bytes rate": when each piece was handed over and where it is in played.pcm
 *   events.txt   "clock nanos text": the voice trace, with what was heard and said
 *   info.txt     phone, app version, settings and where the sound was going
 *
 * All moments are on one clock (nanoseconds since the phone started), so the sound that went out
 * and the sound that came back can be laid over each other afterwards. Nothing leaves the phone
 * until the user shares a recording.
 */
object Diag {
    /** A recording stops by itself after this many minutes. */
    const val MAX_MINUTES = 20

    /** Older recordings are deleted when all of them together take more than this. */
    private const val KEEP_BYTES = 300L * 1024 * 1024

    @Volatile
    var on = false
        private set

    private var dir: File? = null
    private var mic: BufferedOutputStream? = null
    private var micIdx: Writer? = null
    private var played: BufferedOutputStream? = null
    private var playedIdx: Writer? = null
    private var events: Writer? = null
    private var micBytes = 0L
    private var playedBytes = 0L
    private var micMarked = 0L
    private var wasMuted = false
    private var began = 0L
    private val clock = SimpleDateFormat("HH:mm:ss.SSS", Locale.US)

    fun root(context: Context) = File(context.filesDir, "diagnostics")

    /** The recordings on this phone, newest first. */
    fun sessions(context: Context): List<File> =
        root(context).listFiles { f -> f.isDirectory }?.sortedByDescending { it.name }.orEmpty()

    fun size(context: Context): Long = sessions(context).sumOf { s -> s.listFiles()?.sumOf { it.length() } ?: 0L }

    @Synchronized
    fun deleteAll(context: Context) {
        if (on) stop()
        root(context).deleteRecursively()
        File(context.cacheDir, "diagnostics").deleteRecursively()
    }

    /** Begins a recording. [info] is written down as it is. */
    @Synchronized
    fun start(context: Context, info: String): Boolean {
        if (on) return true
        return runCatching {
            // make room first: the oldest recordings go
            val all = sessions(context)
            var total = size(context)
            for (old in all.reversed()) {
                if (total <= KEEP_BYTES) break
                total -= old.listFiles()?.sumOf { it.length() } ?: 0L
                old.deleteRecursively()
            }
            val d = File(root(context), SimpleDateFormat("yyyyMMdd-HHmmss", Locale.US).format(Date())).apply { mkdirs() }
            File(d, "info.txt").writeText(info)
            mic = BufferedOutputStream(FileOutputStream(File(d, "mic.pcm")), 1 shl 16)
            micIdx = File(d, "mic.idx").bufferedWriter()
            played = BufferedOutputStream(FileOutputStream(File(d, "played.pcm")), 1 shl 16)
            playedIdx = File(d, "played.idx").bufferedWriter()
            events = File(d, "events.txt").bufferedWriter()
            micBytes = 0
            playedBytes = 0
            micMarked = 0
            wasMuted = false
            began = SystemClock.elapsedRealtime()
            dir = d
            on = true
            log("recording started")
            true
        }.getOrElse {
            closeAll()
            false
        }
    }

    @Synchronized
    fun stop() {
        if (!on) return
        log("recording stopped")
        on = false
        closeAll()
    }

    private fun closeAll() {
        for (c in listOf(mic, micIdx, played, playedIdx, events)) runCatching { c?.close() }
        mic = null
        micIdx = null
        played = null
        playedIdx = null
        events = null
        dir = null
    }

    /** What the microphone just delivered. [muted] tells that the app itself was not listening to it. */
    @Synchronized
    fun mic(buf: ByteArray, n: Int, muted: Boolean) {
        if (!on) return
        runCatching {
            if (micBytes - micMarked >= 16000 || muted != wasMuted || micBytes == 0L) { // every half second, and when listening changes
                micIdx?.write("$micBytes ${SystemClock.elapsedRealtimeNanos()} ${if (muted) 1 else 0}\n")
                micMarked = micBytes
                wasMuted = muted
            }
            mic?.write(buf, 0, n)
            micBytes += n
        }
        if (SystemClock.elapsedRealtime() - began > MAX_MINUTES * 60_000L) {
            log("recording is $MAX_MINUTES minutes long: stopped")
            stop()
        }
    }

    /** Sound the app is handing to the loudspeaker right now. */
    @Synchronized
    fun played(buf: ByteArray, off: Int, n: Int, rate: Int) {
        if (!on || n <= 0) return
        runCatching {
            playedIdx?.write("${SystemClock.elapsedRealtimeNanos()} $playedBytes $n $rate\n")
            played?.write(buf, off, n)
            playedBytes += n
        }
    }

    @Synchronized
    fun log(msg: String) {
        if (!on) return
        runCatching {
            events?.write(clock.format(Date()) + " " + SystemClock.elapsedRealtimeNanos() + " " + msg.replace('\n', ' ') + "\n")
            events?.flush()
        }
    }

    private fun wavHeader(bytes: Long, rate: Int): ByteArray =
        ByteBuffer.allocate(44).order(ByteOrder.LITTLE_ENDIAN).apply {
            put("RIFF".toByteArray()); putInt((36 + bytes).toInt()); put("WAVE".toByteArray())
            put("fmt ".toByteArray()); putInt(16); putShort(1); putShort(1); putInt(rate); putInt(rate * 2); putShort(2); putShort(16)
            put("data".toByteArray()); putInt(bytes.toInt())
        }.array()

    /**
     * Packs one recording into a single file that can be shared. The two sounds are packed as WAV
     * files, so they can be listened to as they are.
     */
    fun zip(context: Context, session: File): File? = runCatching {
        synchronized(this) {
            for (c in listOf(mic, micIdx, played, playedIdx, events)) runCatching { c?.flush() }
        }
        val out = File(File(context.cacheDir, "diagnostics").apply { mkdirs() }, "caduceus-recording-" + session.name + ".zip")
        val playedRate = runCatching { File(session, "played.idx").useLines { it.first().split(" ")[3].toInt() } }.getOrDefault(24000)
        ZipOutputStream(BufferedOutputStream(FileOutputStream(out))).use { z ->
            for (f in session.listFiles().orEmpty().sortedBy { it.name }) {
                val pcm = f.name.endsWith(".pcm")
                z.putNextEntry(ZipEntry(if (pcm) f.name.removeSuffix(".pcm") + ".wav" else f.name))
                if (pcm) z.write(wavHeader(f.length(), if (f.name == "mic.pcm") 16000 else playedRate))
                f.inputStream().use { it.copyTo(z, 1 shl 16) }
                z.closeEntry()
            }
        }
        out
    }.getOrNull()
}
