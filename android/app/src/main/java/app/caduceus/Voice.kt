package app.caduceus

import android.annotation.SuppressLint
import android.content.Context
import android.media.AudioAttributes
import android.media.AudioDeviceInfo
import android.media.AudioFormat
import android.media.AudioManager
import android.media.AudioRecord
import android.media.AudioTrack
import android.media.AudioDeviceCallback
import android.media.MediaCodec
import android.media.MediaDataSource
import android.media.MediaExtractor
import android.media.MediaFormat
import android.media.MediaRecorder
import android.media.audiofx.AcousticEchoCanceler
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import java.util.Locale
import android.media.audiofx.NoiseSuppressor
import android.os.Build
import kotlin.concurrent.thread

/**
 * Removes what should not be read aloud from an answer that arrives in small pieces: code
 * listings, markup signs and the lines that only carry a file path.
 */
/**
 * Whether a character is a little picture and not something to pronounce: a smiley, a tick, a
 * star, a flag. Voices do different things with these. Some skip them, some read out their
 * names, and some stop there and say nothing more. So they are never given to a voice at all.
 * Pictures beyond the first 65536 characters arrive as two halves; both are dropped.
 */
fun isPictureSign(ch: Char): Boolean {
    val c = ch.code
    return Character.isSurrogate(ch) ||
        c in 0x2600..0x27BF || // weather, zodiac, ticks and crosses, dingbats
        c in 0x2B00..0x2BFF || // stars and arrows drawn as pictures
        c in 0x2300..0x23FF || // watches, hourglasses, keys of a keyboard
        c in 0x25A0..0x25FF || // squares, circles and triangles
        c in 0xFE00..0xFE0F || // "show the previous one as a picture"
        c == 0x200D || c == 0x20E3 || c == 0x3030 || c == 0x303D || c == 0x3297 || c == 0x3299
}

class SpeechFilter {
    private var inCode = false
    private var ticks = 0
    private val line = StringBuilder() // start of the current line, held back until we know what kind of line it is
    private var lineOpen = true // still deciding about this line
    private var skipLine = false

    fun feed(delta: String): String {
        val out = StringBuilder()
        for (ch in delta) {
            if (ch == '`') {
                ticks++
                if (ticks == 3) {
                    inCode = !inCode
                    ticks = 0
                    if (!inCode) out.append(" ")
                }
                continue
            }
            ticks = 0
            if (ch == '\n') {
                if (lineOpen && !inCode && !isMedia(line)) out.append(line)
                line.clear()
                lineOpen = true
                skipLine = false
                if (!inCode) out.append('\n')
                continue
            }
            if (inCode || skipLine) continue
            if (ch == '*' || ch == '#' || ch == '|' || ch == '>') continue
            if (isPictureSign(ch)) continue
            if (lineOpen) {
                line.append(ch)
                if (line.length >= 8) {
                    lineOpen = false
                    if (isMedia(line)) skipLine = true else out.append(line)
                    line.clear()
                }
            } else {
                out.append(ch)
            }
        }
        return out.toString()
    }

    /** What is still held back when the answer ends. */
    fun finish(): String = if (lineOpen && !inCode && !isMedia(line)) line.toString().also { line.clear() } else ""

    private fun isMedia(s: CharSequence) = s.trimStart().let { it.startsWith("MEDIA:") || it.startsWith("::prev") || it.startsWith("![") }
}

/**
 * The phone's sound for voice: plays speech that arrives in pieces, and feeds the microphone to
 * the listener during a hands-free conversation. It decides nothing itself.
 */
class VoiceAudio(private val context: Context) {
    private val manager = context.getSystemService(AudioManager::class.java)

    // ---- the phone's own voice ----
    //
    // The voice of Hermes comes from a speech service that sometimes refuses a sentence. The phone
    // then says that sentence itself, with the voice built into Android, so that nothing of an
    // answer is left out. Whoever prefers it can have the phone say everything: it starts at once.

    /** Whether the microphone has to be closed while the phone's own voice speaks. */
    @Volatile
    var closeMicWhilePhoneSpeaks: () -> Boolean = { false }

    /** Called when a sentence could not be said by anyone: neither by Hermes's voice nor by the phone. */
    @Volatile
    var onUnspeakable: () -> Unit = {}

    /** The language of text that does not show it by its letters, as a code such as "de". */
    @Volatile
    var languageHint: () -> String = { "en" }

    @Volatile
    private var phoneVoiceReady = false
    /** Called once with the languages the phone's own voice speaks, when that is known. */
    @Volatile
    var onPhoneVoices: (List<String>) -> Unit = {}

    private var phoneVoiceHolder: TextToSpeech? = null
    private val phoneVoice: TextToSpeech? = runCatching {
        TextToSpeech(context.applicationContext) { status ->
            phoneVoiceReady = status == TextToSpeech.SUCCESS
            thread(name = "phone-voices") {
                val engine = phoneVoiceHolder
                val can = if (!phoneVoiceReady || engine == null) emptyList() else listOf("en-US", "de-DE", "es-ES", "fr-FR", "ru-RU", "uk-UA", "zh-CN", "ja-JP", "ko-KR")
                    .filter { runCatching { engine.isLanguageAvailable(Locale.forLanguageTag(it)) >= TextToSpeech.LANG_AVAILABLE }.getOrDefault(false) }
                    .map { it.substringBefore('-') }
                vlog("the phone's own voice speaks: " + can.joinToString(","))
                onPhoneVoices(can)
            }
        }.also { phoneVoiceHolder = it }
    }.getOrNull()

    private var phoneVoiceLocale: Locale? = null
    private var phoneVoiceInCall = false

    // Where the phone's own voice has got to in the text it is saying. The engine reports the word
    // it is about to say; not every engine does, and then the place is worked out from the time.
    @Volatile
    private var saidTo = 0
    @Volatile
    private var rangesSeen = false
    private var progressWatched = false
    private val progress = object : UtteranceProgressListener() {
        override fun onStart(utteranceId: String?) {}
        override fun onDone(utteranceId: String?) {}
        @Deprecated("Deprecated in Java")
        override fun onError(utteranceId: String?) {}
        override fun onRangeStart(utteranceId: String?, start: Int, end: Int, frame: Int) {
            saidTo = start
            rangesSeen = true
        }
    }

    /** How many letters of [said] to skip when going on after [ms] of speaking: back to the start of a word. */
    private fun reached(said: String, ms: Long): Int {
        var at = if (rangesSeen) saidTo else (ms * 13 / 1000).toInt() - 12 // about 13 letters a second, and a little back to be safe
        at = at.coerceIn(0, said.length)
        while (at > 0 && !said[at - 1].isWhitespace()) at--
        return at
    }

    private fun localeFor(text: String): Locale {
        var han = 0
        var cyrillic = 0
        var ukrainian = 0
        var latin = 0
        for (ch in text) {
            when {
                Character.UnicodeScript.of(ch.code) == Character.UnicodeScript.HAN -> han++
                ch in "іїєґІЇЄҐ" -> {
                    ukrainian++
                    cyrillic++
                }
                Character.UnicodeScript.of(ch.code) == Character.UnicodeScript.CYRILLIC -> cyrillic++
                ch.isLetter() -> latin++
            }
        }
        val hint = languageHint()
        return when {
            han > 0 && han >= latin -> Locale.SIMPLIFIED_CHINESE
            cyrillic > latin -> Locale.forLanguageTag(if (ukrainian > 0 || hint == "uk") "uk-UA" else "ru-RU")
            hint in setOf("de", "es", "fr", "en") -> Locale.forLanguageTag(hint)
            else -> Locale.ENGLISH
        }
    }

    /**
     * The phone's speech engine may have picked a voice that is made on the internet. This app
     * wants the phone's own voice to stay on the phone, so such a voice is changed for one of the
     * same language that needs no network, when the phone has one.
     */
    private fun keepOnPhone(voice: TextToSpeech, locale: Locale) {
        runCatching {
            val now = voice.voice ?: return
            if (!now.isNetworkConnectionRequired) return
            voice.voices
                ?.filter {
                    it.locale.language == locale.language && !it.isNetworkConnectionRequired &&
                        !it.features.contains(TextToSpeech.Engine.KEY_FEATURE_NOT_INSTALLED)
                }
                ?.maxByOrNull { (if (it.locale.country == locale.country) 1000 else 0) + it.quality }
                ?.let {
                    voice.voice = it
                    vlog("the phone's voice for " + locale.toLanguageTag() + " needed the network: changed to " + it.name)
                }
        }
    }

    /** Says [text] with the phone's built-in voice. Returns when it has been said, or when the speech is stopped. */
    private fun sayOnPhone(text: String) {
        val voice = phoneVoice
        if (voice == null || !phoneVoiceReady) {
            onUnspeakable()
            return
        }
        val locale = localeFor(text)
        if (locale != phoneVoiceLocale && voice.isLanguageAvailable(locale) < TextToSpeech.LANG_AVAILABLE) {
            vlog("the phone has no voice for " + locale.toLanguageTag())
            onUnspeakable() // this phone has no voice for that language
            return
        }
        if (locale != phoneVoiceLocale || callMode != phoneVoiceInCall) { // asking again for every sentence makes the engine load the language again
            voice.language = locale
            keepOnPhone(voice, locale)
            voice.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(if (callMode) AudioAttributes.USAGE_VOICE_COMMUNICATION else AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build(),
            )
            phoneVoiceLocale = locale
            phoneVoiceInCall = callMode
        }
        // On a phone that was not found to remove its own echo, the microphone must not listen
        // while the phone itself talks: it would take the phone's voice for the user's.
        val wasMuted = muted
        if (closeMicWhilePhoneSpeaks()) muted = true
        if (!progressWatched) {
            voice.setOnUtteranceProgressListener(progress)
            progressWatched = true
        }
        var from = 0 // what is before this has been said
        sayingPiece = text
        sayingShare = 0.0
        while (playing) {
            if (paused) {
                Thread.sleep(30)
                continue
            }
            val rest = text.substring(from)
            if (rest.isBlank()) break
            vlog(if (from == 0) "the phone says " + text.length + " letters in " + locale.toLanguageTag()
                else "the phone goes on from letter " + from + " of " + text.length)
            saidTo = 0
            rangesSeen = false
            if (Diag.on) Diag.log("the phone's own voice begins: $rest")
            voice.speak(rest, TextToSpeech.QUEUE_FLUSH, null, "caduceus")
            var waited = 0
            while (playing && !paused && !voice.isSpeaking && waited < 60) { // it takes a moment to begin
                Thread.sleep(25)
                waited++
            }
            val began = android.os.SystemClock.elapsedRealtime()
            while (playing && !paused && voice.isSpeaking) {
                Thread.sleep(40)
                sayingShare = (from + reached(rest, android.os.SystemClock.elapsedRealtime() - began)).toDouble() / text.length.coerceAtLeast(1)
            }
            if (playing && paused) {
                // Held to listen. When the speech goes on, it goes on from the word it was at,
                // not from the beginning of the sentence.
                voice.stop()
                from += reached(rest, android.os.SystemClock.elapsedRealtime() - began)
                continue
            }
            break
        }
        if (!playing) voice.stop() else pieceSaid()
        if (Diag.on) Diag.log("the phone's own voice is silent again")
        if (!wasMuted) muted = false
    }

    /**
     * Says a short notice with the phone's own voice, outside any answer: for example that the
     * model is still loading. The microphone does not listen while it is said.
     */
    fun announce(text: String) {
        val voice = phoneVoice ?: return
        if (!phoneVoiceReady || playing) return
        runCatching {
            val locale = localeFor(text)
            if (voice.isLanguageAvailable(locale) >= TextToSpeech.LANG_AVAILABLE) {
                voice.language = locale
                keepOnPhone(voice, locale)
            }
            voice.setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(if (callMode) AudioAttributes.USAGE_VOICE_COMMUNICATION else AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build(),
            )
            phoneVoiceLocale = null // the next sentence sets its own language and route again
            val wasMuted = muted
            muted = true
            vlog("the phone says a notice of " + text.length + " letters")
            voice.speak(text, TextToSpeech.QUEUE_FLUSH, null, "caduceus-notice")
            thread(name = "notice") {
                Thread.sleep(300)
                var n = 0
                while (voice.isSpeaking && !playing && n < 150) {
                    Thread.sleep(40)
                    n++
                }
                Thread.sleep(250)
                if (!wasMuted && !playing) muted = false // an answer that began meanwhile decides for itself
            }
        }
    }

    // ---- where the sound goes, in words, for the diagnostic recording ----

    private fun kind(d: AudioDeviceInfo?): String {
        if (d == null) return "unknown"
        val what = when (d.type) {
            AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "phone loudspeaker"
            AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "earpiece"
            AudioDeviceInfo.TYPE_BUILTIN_MIC -> "phone microphone"
            AudioDeviceInfo.TYPE_BLUETOOTH_A2DP -> "Bluetooth for music"
            AudioDeviceInfo.TYPE_BLUETOOTH_SCO -> "Bluetooth for calls"
            AudioDeviceInfo.TYPE_BLE_HEADSET -> "Bluetooth LE headset"
            AudioDeviceInfo.TYPE_BLE_SPEAKER -> "Bluetooth LE speaker"
            AudioDeviceInfo.TYPE_WIRED_HEADSET -> "wired headset"
            AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "wired headphones"
            AudioDeviceInfo.TYPE_USB_HEADSET -> "USB headset"
            AudioDeviceInfo.TYPE_USB_DEVICE -> "USB device"
            AudioDeviceInfo.TYPE_BUS -> "car audio bus"
            AudioDeviceInfo.TYPE_TELEPHONY -> "telephone line"
            else -> "type " + d.type
        }
        return what + " \"" + d.productName + "\""
    }

    /** Where sound can go out and come in right now, and how loud the phone is set. */
    fun route(): String = runCatching {
        val outs = manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS).joinToString("; ") { kind(it) }
        val ins = manager.getDevices(AudioManager.GET_DEVICES_INPUTS).joinToString("; ") { kind(it) }
        val volume = manager.getStreamVolume(AudioManager.STREAM_MUSIC).toString() + " of " + manager.getStreamMaxVolume(AudioManager.STREAM_MUSIC)
        "outputs: $outs | inputs: $ins | microphone in use: ${kind(record?.routedDevice)} | speech goes to: ${kind(track?.routedDevice)}" +
            " | media volume $volume | audio mode ${manager.mode} | counted as headset: ${headset()} | microphone kind: $micSource" +
            " | Bluetooth hands-free in use: $callMode"
    }.getOrDefault("unknown")

    private var watchingDevices = false

    /** Runs whenever something is plugged in, connected or taken away, such as a car. */
    @Volatile
    var onDevicesChanged: (() -> Unit)? = null

    /** Watches for things being plugged in or connected, such as a car, and notes them in the trace. */
    private fun watchDevices() {
        if (watchingDevices) return
        watchingDevices = true
        runCatching {
            manager.registerAudioDeviceCallback(object : AudioDeviceCallback() {
                override fun onAudioDevicesAdded(added: Array<out AudioDeviceInfo>?) {
                    if (Diag.on) Diag.log("audio devices added: " + route())
                    onDevicesChanged?.invoke()
                }

                override fun onAudioDevicesRemoved(removed: Array<out AudioDeviceInfo>?) {
                    if (Diag.on) Diag.log("audio devices removed: " + route())
                    onDevicesChanged?.invoke()
                }
            }, null)
        }
    }

    private fun isPacked(chunk: ByteArray) = chunk.size > 5 && chunk[0].toInt() == 0 && chunk[4].toInt() == 0 &&
        ((chunk[1] == 'm'.code.toByte() && chunk[2] == 'p'.code.toByte() && chunk[3] == '3'.code.toByte()) ||
            (chunk[1] == 'p'.code.toByte() && chunk[2] == 'k'.code.toByte() && chunk[3] == 'd'.code.toByte()))

    /**
     * Turns a packed piece of speech into raw sound: 16-bit mono samples at [wanted] samples per
     * second. Returns null if the phone cannot read it; that piece is then silent, the rest goes on.
     */
    private fun unpack(marked: ByteArray, wanted: Int): ByteArray? {
        val data = marked.copyOfRange(5, marked.size)
        var extractor: MediaExtractor? = null
        var codec: MediaCodec? = null
        return try {
            extractor = MediaExtractor().apply {
                setDataSource(object : MediaDataSource() {
                    override fun readAt(position: Long, buffer: ByteArray, offset: Int, size: Int): Int {
                        if (position >= data.size) return -1
                        val n = minOf(size, data.size - position.toInt())
                        System.arraycopy(data, position.toInt(), buffer, offset, n)
                        return n
                    }

                    override fun getSize(): Long = data.size.toLong()

                    override fun close() {}
                })
            }
            val index = (0 until extractor.trackCount).firstOrNull {
                extractor.getTrackFormat(it).getString(MediaFormat.KEY_MIME)?.startsWith("audio/") == true
            } ?: return null
            val format = extractor.getTrackFormat(index)
            extractor.selectTrack(index)
            codec = MediaCodec.createDecoderByType(format.getString(MediaFormat.KEY_MIME)!!)
            codec.configure(format, null, null, 0)
            codec.start()
            var rate = format.getInteger(MediaFormat.KEY_SAMPLE_RATE)
            var channels = format.getInteger(MediaFormat.KEY_CHANNEL_COUNT)
            val out = java.io.ByteArrayOutputStream(data.size * 8)
            val info = MediaCodec.BufferInfo()
            var fed = false
            var stalls = 0
            while (stalls < 400) {
                if (!fed) {
                    val i = codec.dequeueInputBuffer(5_000)
                    if (i >= 0) {
                        val n = extractor.readSampleData(codec.getInputBuffer(i)!!, 0)
                        if (n < 0) {
                            codec.queueInputBuffer(i, 0, 0, 0, MediaCodec.BUFFER_FLAG_END_OF_STREAM)
                            fed = true
                        } else {
                            codec.queueInputBuffer(i, 0, n, extractor.sampleTime, 0)
                            extractor.advance()
                        }
                    }
                }
                val o = codec.dequeueOutputBuffer(info, 5_000)
                if (o >= 0) {
                    stalls = 0
                    if (info.size > 0) {
                        val piece = ByteArray(info.size)
                        codec.getOutputBuffer(o)!!.apply {
                            position(info.offset)
                            get(piece)
                        }
                        out.write(piece)
                    }
                    codec.releaseOutputBuffer(o, false)
                    if (info.flags and MediaCodec.BUFFER_FLAG_END_OF_STREAM != 0) break
                } else if (o == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    rate = codec.outputFormat.getInteger(MediaFormat.KEY_SAMPLE_RATE)
                    channels = codec.outputFormat.getInteger(MediaFormat.KEY_CHANNEL_COUNT)
                } else {
                    stalls++
                }
            }
            fit(out.toByteArray(), channels, rate, wanted)
        } catch (e: Exception) {
            vlog("a piece of speech could not be unpacked: " + e.javaClass.simpleName)
            null
        } finally {
            runCatching { codec?.stop() }
            runCatching { codec?.release() }
            runCatching { extractor?.release() }
        }
    }

    /** Makes sound mono and brings it to [wanted] samples per second, if it is not that already. */
    private fun fit(pcm: ByteArray, channels: Int, rate: Int, wanted: Int): ByteArray {
        if (channels == 1 && rate == wanted) return pcm
        val frames = pcm.size / (2 * channels)
        fun sample(i: Int): Int { // frame i, the channels averaged
            var sum = 0
            for (c in 0 until channels) {
                val at = (i * channels + c) * 2
                sum += (pcm[at].toInt() and 0xff) or (pcm[at + 1].toInt() shl 8)
            }
            return sum / channels
        }
        val count = if (rate == wanted) frames else (frames.toLong() * wanted / rate).toInt()
        val out = ByteArray(count * 2)
        for (k in 0 until count) {
            val v = if (rate == wanted) {
                sample(k)
            } else {
                val x = k.toDouble() * rate / wanted
                val i = x.toInt().coerceAtMost(frames - 1)
                val j = (i + 1).coerceAtMost(frames - 1)
                (sample(i) + (sample(j) - sample(i)) * (x - i)).toInt()
            }
            out[2 * k] = v.toByte()
            out[2 * k + 1] = (v shr 8).toByte()
        }
        return out
    }

    private fun isTextMark(chunk: ByteArray) = chunk.size >= 5 && chunk[0].toInt() == 0 && chunk[1] == 't'.code.toByte() &&
        chunk[2] == 'x'.code.toByte() && chunk[3] == 't'.code.toByte() && chunk[4].toInt() == 0

    // How far into the answer the voice has got: the pieces that were said to their end, the piece
    // being said, and how much of that. Asked for when the user interrupts, so that "go on" can
    // go on from that word.
    @Volatile
    private var saidPieces = ""
    @Volatile
    private var sayingPiece = ""
    @Volatile
    private var sayingShare = 0.0

    /** The words of the present answer that have left the loudspeaker so far, cut at the end of a word. */
    fun spokenSoFar(): String {
        val piece = sayingPiece
        var n = (piece.length * sayingShare).toInt().coerceIn(0, piece.length)
        while (n > 0 && n < piece.length && !piece[n].isWhitespace()) n--
        return (saidPieces + " " + piece.substring(0, n)).trim()
    }

    private fun pieceSaid() {
        saidPieces = (saidPieces + " " + sayingPiece).trim()
        sayingPiece = ""
        sayingShare = 0.0
    }

    private fun isSayMark(chunk: ByteArray) = chunk.size > 5 && chunk[0].toInt() == 0 && chunk[1] == 's'.code.toByte() &&
        chunk[2] == 'a'.code.toByte() && chunk[3] == 'y'.code.toByte() && chunk[4].toInt() == 0

    // ---- playing ----

    private var track: AudioTrack? = null
    private var player: Thread? = null

    @Volatile
    private var playing = false

    @Volatile
    private var ending = false

    @Volatile
    private var paused = false

    /** Starts playing what arrives through [Native.nextAudio]. [onFinished] runs when the last sound has been heard. */
    fun play(rate: Int, conversation: Boolean, onFinished: () -> Unit) {
        stopPlaying()
        val format = AudioFormat.Builder().setEncoding(AudioFormat.ENCODING_PCM_16BIT).setSampleRate(rate)
            .setChannelMask(AudioFormat.CHANNEL_OUT_MONO).build()
        // Always played as ordinary media, at the loudspeaker's full quality. Playing it "like a phone
        // call" would let the phone remove its own echo, but phones then narrow the sound to telephone
        // quality, and the echo removal proved unreliable anyway.
        // The one exception is a conversation over Bluetooth hands-free: there the sound must go
        // the way of a call, or it would not reach the car at all.
        val attributes = AudioAttributes.Builder()
            .setUsage(if (callMode && conversation) AudioAttributes.USAGE_VOICE_COMMUNICATION else AudioAttributes.USAGE_MEDIA)
            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build()
        // A small buffer: the sound leaves the loudspeaker soon after it is handed over, and stops soon after a stop.
        val size = maxOf(AudioTrack.getMinBufferSize(rate, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT), rate * 2 * 120 / 1000)
        val t = try {
            AudioTrack.Builder().setAudioAttributes(attributes).setAudioFormat(format).setBufferSizeInBytes(size)
                .setTransferMode(AudioTrack.MODE_STREAM).build().also { it.play() }
        } catch (e: Exception) {
            onFinished()
            return
        }
        track = t
        playing = true
        ending = false
        paused = false
        saidPieces = ""
        sayingPiece = ""
        sayingShare = 0.0
        player = thread(name = "speech-player") {
            var written = 0L
            var words: String? = null // the words of the sound that comes next
            var voiceQueued = false // sound of Hermes's voice was handed to the loudspeaker since the phone last spoke
            var voiceUntil = 0L // and it ends at this position
            var idle = 0
            val hush = ByteArray(rate / 10) // 50 ms of silence
            // For the diagnostic recording: once a second, which sample the phone says is leaving
            // the loudspeaker at which moment. Against what was handed over, that is the delay.
            var stamped = 0L
            val stamp = android.media.AudioTimestamp()
            fun stampNow() {
                val now = android.os.SystemClock.elapsedRealtime()
                if (!Diag.on || now - stamped < 1000) return
                stamped = now
                if (runCatching { t.getTimestamp(stamp) }.getOrDefault(false)) {
                    Diag.log("loudspeaker: sample ${stamp.framePosition} of $written handed over is out at ${stamp.nanoTime}, through " + kind(t.routedDevice))
                }
            }
            while (playing) {
                if (paused) {
                    Thread.sleep(30)
                    continue
                }
                val arrived = try {
                    Native.nextAudio(60)
                } catch (e: Throwable) {
                    null
                }
                // Speech mostly arrives packed, as MP3, a whole piece at a time: an eighth of the
                // data of raw sound. It is unpacked here, which takes a few hundredths of a second.
                if (arrived != null && isTextMark(arrived)) {
                    words = String(arrived, 5, arrived.size - 5, Charsets.UTF_8)
                    continue
                }
                val chunk = if (arrived != null && isPacked(arrived)) unpack(arrived, rate) else arrived
                if (chunk != null && isSayMark(chunk)) {
                    idle = 0
                    // Text instead of sound: the phone says it itself. If the voice of Hermes was
                    // heard just before, the loudspeaker finishes that first. Otherwise there is
                    // nothing to wait for: only silence was played, and waiting for silence to
                    // "finish" once cost five seconds before the first word.
                    if (voiceQueued) {
                        var waited = 0
                        while (playing && t.playbackHeadPosition < voiceUntil && waited < 40) {
                            Thread.sleep(20)
                            waited++
                        }
                        voiceQueued = false
                    }
                    sayOnPhone(String(chunk, 5, chunk.size - 5, Charsets.UTF_8))
                } else if (chunk != null) {
                    idle = 0
                    sayingPiece = words ?: ""
                    sayingShare = 0.0
                    words = null
                    // What was handed over is not out of the loudspeaker yet: about this much is on its way.
                    val onItsWay = rate * 2 * 3 / 10
                    // Played in short slices, each reported to the listener just before it is played,
                    // so the echo canceller always knows what the loudspeaker is about to say.
                    var off = 0
                    while (off < chunk.size && playing) {
                        if (paused) {
                            Thread.sleep(30)
                            continue
                        }
                        val len = minOf(hush.size, chunk.size - off)
                        if (Diag.on) Diag.played(chunk, off, len, rate)
                        runCatching { Native.pushPlayed(chunk.copyOfRange(off, off + len), rate) }
                        var done = 0
                        while (done < len && playing) {
                            val n = t.write(chunk, off + done, len - done)
                            if (n < 0) break
                            if (n == 0) Thread.sleep(5)
                            done += n
                        }
                        off += len
                        sayingShare = (off - onItsWay).coerceAtLeast(0).toDouble() / chunk.size
                    }
                    if (playing) pieceSaid() // if it was stopped, the piece stays "being said" for whoever asks how far it got
                    written += chunk.size / 2
                    voiceQueued = true
                    voiceUntil = written
                    stampNow()
                } else if (!ending) {
                    // Between two sentences the next one may not be ready yet. Playing silence keeps
                    // the loudspeaker running, which keeps the phone's echo removal steady. If the
                    // sound stops and starts, a burst of our own voice leaks into the microphone.
                    if (Diag.on) Diag.played(hush, 0, hush.size, rate)
                    runCatching { Native.pushPlayed(hush, rate) }
                    t.write(hush, 0, hush.size)
                    written += hush.size / 2
                    stampNow()
                } else if (++idle >= 3) {
                    // Everything has arrived. Wait until the loudspeaker has caught up, then report.
                    var waited = 0
                    while (playing && t.playbackHeadPosition < written && waited < 150) {
                        Thread.sleep(40)
                        waited++
                    }
                    break
                }
            }
            val natural = playing
            playing = false
            runCatching { Native.pushPlayed(ByteArray(0), rate) }
            runCatching { t.stop() }
            runCatching { t.release() }
            if (natural) onFinished()
        }
    }

    /** No more sound will arrive after what is already queued. */
    fun endPlaying() {
        ending = true
    }

    val isPlaying get() = playing

    /** Holds the speech where it is, without losing any of it. */
    fun pausePlaying() {
        paused = true
        runCatching { track?.pause() }
    }

    fun resumePlaying() {
        paused = false
        runCatching { track?.play() }
    }

    /** Falls silent at once. */
    fun stopPlaying() {
        playing = false
        paused = false
        runCatching { phoneVoice?.stop() }
        runCatching { track?.pause() }
        runCatching { track?.flush() }
        player?.let { if (it != Thread.currentThread()) runCatching { it.join(500) } }
        player = null
        track = null
    }

    // ---- listening ----

    private var record: AudioRecord? = null
    private var echoEffect: AcousticEchoCanceler? = null

    /** Which microphone to open: "recognition" or "communication", with "+aec" to add the phone's echo canceller. */
    @Volatile
    var micSource = "recognition"

    @Volatile
    private var listening = false

    /** When true, the microphone is not passed on. Used while Hermes speaks and interrupting by voice is off. */
    @Volatile
    var muted = false

    /**
     * True when the sound goes to a headset or earphones. Only then can the microphone stay open
     * while Hermes speaks: on the loudspeaker it would hear Hermes and take that for the user.
     */
    fun headset(): Boolean = runCatching {
        val kinds = setOf(
            AudioDeviceInfo.TYPE_BLUETOOTH_SCO, AudioDeviceInfo.TYPE_BLUETOOTH_A2DP, AudioDeviceInfo.TYPE_BLE_HEADSET,
            AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES, AudioDeviceInfo.TYPE_USB_HEADSET,
        )
        manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS).any { it.type in kinds }
    }.getOrDefault(false)

    // The phone is deliberately not switched into its "call" mode for a conversation. That mode
    // gives echo removal, but it also degrades everything the loudspeaker plays. Instead the
    // microphone is simply closed while Hermes speaks on the loudspeaker; see AppModel.
    // ---- Bluetooth hands-free ----
    //
    // A car plays the app's voice through its own loudspeakers, half a second late, and the
    // phone's microphone hears all of it: over the music connection, Hermes hears itself and
    // nothing in the phone can remove that. The call connection is made for exactly this. The car
    // listens with its own microphone and removes its own echo, as it does in a phone call.
    // Telephone quality is the price.

    /** Whether the user wants conversations to use a Bluetooth hands-free connection when there is one. */
    @Volatile
    var wantHandsFree: () -> Boolean = { true }

    /** A conversation is running over the Bluetooth call connection right now. */
    @Volatile
    var callMode = false
        private set

    private fun handsFreeDevice(): AudioDeviceInfo? = runCatching {
        if (android.os.Build.VERSION.SDK_INT >= 31) {
            manager.availableCommunicationDevices.firstOrNull { it.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO || it.type == AudioDeviceInfo.TYPE_BLE_HEADSET }
        } else {
            manager.getDevices(AudioManager.GET_DEVICES_OUTPUTS).firstOrNull { it.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO }
        }
    }.getOrNull()

    /** There is a Bluetooth hands-free connection that a conversation could use. */
    fun handsFreeThere(): Boolean = handsFreeDevice() != null

    /** Called before a conversation opens the microphone. Takes the hands-free connection if there is one and it is wanted. */
    fun enterConversation() {
        callMode = false
        if (!wantHandsFree()) return
        val device = handsFreeDevice() ?: return
        runCatching {
            manager.mode = AudioManager.MODE_IN_COMMUNICATION
            callMode = if (android.os.Build.VERSION.SDK_INT >= 31) {
                manager.setCommunicationDevice(device)
            } else {
                @Suppress("DEPRECATION")
                manager.startBluetoothSco()
                @Suppress("DEPRECATION")
                manager.isBluetoothScoOn = true
                true
            }
        }
        if (!callMode) runCatching { manager.mode = AudioManager.MODE_NORMAL }
        vlog("Bluetooth hands-free: " + (if (callMode) "in use, through " + kind(device) else "there, but could not be switched on"))
    }

    fun leaveConversation() {
        if (!callMode) return
        callMode = false
        runCatching {
            if (android.os.Build.VERSION.SDK_INT >= 31) {
                manager.clearCommunicationDevice()
            } else {
                @Suppress("DEPRECATION")
                manager.isBluetoothScoOn = false
                @Suppress("DEPRECATION")
                manager.stopBluetoothSco()
            }
            manager.mode = AudioManager.MODE_NORMAL
        }
        vlog("Bluetooth hands-free: given back")
    }

    /** Opens the microphone and passes what it hears to the listener. Returns false if the microphone cannot be used. */
    @SuppressLint("MissingPermission") // the screen asks for the microphone permission before calling this
    fun startListening(rate: Int): Boolean {
        stopListening()
        watchDevices()
        val min = AudioRecord.getMinBufferSize(rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        if (min <= 0) return false
        val r = try {
            // The "voice recognition" microphone is the plain one, without call processing: best for turning speech into text.
            // The "voice communication" one has the phone's own echo removal, which knows what the loudspeaker really plays.
            val source = if (micSource.startsWith("communication")) MediaRecorder.AudioSource.VOICE_COMMUNICATION else MediaRecorder.AudioSource.VOICE_RECOGNITION
            AudioRecord(source, rate, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, maxOf(min, rate / 2))
        } catch (e: Exception) {
            return false
        }
        if (r.state != AudioRecord.STATE_INITIALIZED) {
            r.release()
            return false
        }
        try {
            r.startRecording()
        } catch (e: Exception) {
            r.release()
            return false
        }
        record = r
        listening = true
        if (micSource.endsWith("+aec")) runCatching {
            val e = AcousticEchoCanceler.create(r.audioSessionId)
            e?.enabled = true
            echoEffect = e
            vlog("phone echo canceller: available=${AcousticEchoCanceler.isAvailable()} made=${e != null} on=${e?.enabled}")
        }
        vlog("microphone kind: $micSource")
        thread(name = "microphone") {
            val buf = ByteArray(rate / 50 * 2) // 20 ms
            while (listening) {
                val n = r.read(buf, 0, buf.size)
                if (n <= 0) break
                if (Diag.on) Diag.mic(buf, n, muted)
                if (!muted) runCatching { Native.pushAudio(if (n == buf.size) buf.clone() else buf.copyOf(n)) }
            }
            runCatching { r.stop() }
            r.release()
        }
        return true
    }

    fun stopListening() {
        runCatching { echoEffect?.release() }
        echoEffect = null
        listening = false
        record = null
    }
}
