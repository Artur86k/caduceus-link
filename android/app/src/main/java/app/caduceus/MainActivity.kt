package app.caduceus

import android.content.Intent
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext

class MainActivity : ComponentActivity() {
    private val model: AppModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        Lang.load(this)
        ThemeState.load(this)
        setContent { CaduceusTheme { App(model) } }
        open(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        open(intent)
    }

    /** A tapped notification names the chat it is about. */
    private fun open(intent: Intent?) {
        if (intent?.action != Background.OPEN_SESSION) return
        intent.getStringExtra("session")?.let { model.openSessionById(it, intent.getStringExtra("pc")) }
        intent.action = Intent.ACTION_MAIN // so a screen rotation does not open it again
    }

    override fun onStart() {
        super.onStart()
        Background.foreground = true
        model.sessionId?.let { Background.clear(it) }
        model.onForeground()
    }

    override fun onStop() {
        model.endTalk() // the microphone is never left open while the app is out of sight
        Background.foreground = false
        super.onStop()
    }
}

private enum class Screen { Chat, Sessions, Settings, Scan }

@Composable
fun App(model: AppModel) {
    var screen by rememberSaveable { mutableStateOf(Screen.Chat) }
    var scanned by rememberSaveable { mutableStateOf("") }
    androidx.compose.runtime.LaunchedEffect(model.chatRequests) { if (model.chatRequests > 0) screen = Screen.Chat }

    if (!model.pairing.paired || model.addingPc) {
        if (screen == Screen.Scan) {
            ScanScreen(
                onCode = {
                    scanned = it
                    screen = Screen.Chat
                },
                onBack = { screen = Screen.Chat },
            )
        } else {
            PairScreen(
                model, scanned = scanned, onScannedUsed = { scanned = "" }, onScan = { screen = Screen.Scan },
                // With a PC paired already this screen adds one more, and can be left without doing so.
                onCancel = if (model.pairing.paired) ({ model.addingPc = false }) else null,
            )
        }
        return
    }
    when (screen) {
        Screen.Sessions -> SessionsScreen(
            model,
            onBack = { screen = Screen.Chat },
            onOpen = {
                model.openSession(it)
                screen = Screen.Chat
            },
        )
        Screen.Settings -> SettingsScreen(model, onBack = { screen = Screen.Chat })
        else -> ChatScreen(
            model,
            onSessions = {
                model.loadSessions()
                screen = Screen.Sessions
            },
            onSettings = { screen = Screen.Settings },
        )
    }
}
