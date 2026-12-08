package app.caduceus

import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

/**
 * Starting a conversation from outside the app.
 *
 * The tile "Talk to Hermes" in the phone's quick settings, and the shortcuts that appear when
 * the app's icon is pressed and held, open the app with a word on what to do there: start a
 * hands-free conversation in a new chat, or just begin a new chat. Nothing else happens here.
 * The microphone is opened by the app itself, on screen, and never from the background.
 */
class TalkTile : TileService() {
    override fun onStartListening() {
        qsTile?.apply {
            state = Tile.STATE_INACTIVE
            label = getString(R.string.talk_to_hermes)
            updateTile()
        }
    }

    override fun onClick() {
        if (isLocked) unlockAndRun { launch() } else launch()
    }

    private fun launch() {
        val open = Intent(this, MainActivity::class.java).setAction(TALK).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching {
            if (Build.VERSION.SDK_INT >= 34) {
                startActivityAndCollapse(PendingIntent.getActivity(this, 1, open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
            } else {
                @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
                startActivityAndCollapse(open)
            }
        }
    }

    companion object {
        /** Open the app and start a hands-free conversation in a new chat. */
        const val TALK = "app.caduceus.TALK"

        /** Open the app with a new chat. */
        const val NEW_CHAT = "app.caduceus.NEW_CHAT"

        /** Has the phone ask whether the tile should be added to the quick settings. Android 13 and later can ask that. */
        fun offer(context: Context) {
            if (Build.VERSION.SDK_INT < 33) return
            runCatching {
                context.getSystemService(android.app.StatusBarManager::class.java)?.requestAddTileService(
                    ComponentName(context, TalkTile::class.java),
                    context.getString(R.string.talk_to_hermes),
                    Icon.createWithResource(context, R.drawable.ic_mic),
                    context.mainExecutor,
                ) { }
            }
        }
    }
}
