package app.caduceus

/**
 * The whole native surface of the app: two functions carrying JSON text as bytes, and two carrying sound.
 * They are implemented in Go, in cmd/libcaduceus and internal/bridge of this repository.
 */
object Native {
    init {
        System.loadLibrary("caduceus")
    }

    /** One request in, one answer out. Blocks until done, so never call it on the main thread. */
    external fun call(request: ByteArray): ByteArray

    /** Waits up to [timeoutMs] for the next link event. Returns null when nothing happened. */
    external fun nextEvent(timeoutMs: Int): ByteArray?

    /** Waits up to [timeoutMs] for the next piece of speech to play: 16-bit mono samples. Null when there is none. */
    external fun nextAudio(timeoutMs: Int): ByteArray?

    /** Hands microphone sound to the hands-free listener: 16-bit mono samples at 16 kHz. */
    external fun pushAudio(pcm: ByteArray)

    /**
     * Tells the listener what the loudspeaker is being given, so it can take the app's own voice
     * out of what the microphone hears. An empty array means the loudspeaker has stopped.
     */
    external fun pushPlayed(pcm: ByteArray, rate: Int)
}
