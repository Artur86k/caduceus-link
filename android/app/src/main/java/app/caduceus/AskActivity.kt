package app.caduceus

import android.app.Activity
import android.content.Intent
import android.os.Bundle

/**
 * "Ask Caduceus Link" in the menu that other apps show for selected text.
 *
 * It has no window of its own. It hands the selected text to the main window as shared text, so
 * the text lands in the message field of a new chat, and ends at once. The main window is not
 * named in the menu itself: opened from there it could come up a second time, inside the other
 * app, with a second connection to the PC.
 */
class AskActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val text = intent?.takeIf { it.action == Intent.ACTION_PROCESS_TEXT }
            ?.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString().orEmpty().trim()
        if (text.isNotEmpty()) {
            startActivity(
                Intent(this, MainActivity::class.java).setAction(Intent.ACTION_SEND).setType("text/plain")
                    .putExtra(Intent.EXTRA_TEXT, text).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            )
        }
        finish() // nothing is given back: the text in the other app stays as it is
    }
}
