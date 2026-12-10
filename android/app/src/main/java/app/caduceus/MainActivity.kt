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
        // A window that Android builds anew after a pause was opened for something that is done already.
        if (savedInstanceState == null || intent?.action == Background.OPEN_SESSION) open(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        open(intent)
    }

    private val micForTalk = registerForActivityResult(androidx.activity.result.contract.ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) model.talkFromOutside() else model.message = tr("The microphone permission is needed for voice.")
    }

    /**
     * What the app was opened for. A tapped notification names the chat it is about. Another app
     * shares text, pictures or files. The tile in the quick settings and the shortcuts on the
     * app's icon ask for a conversation or for a new chat.
     */
    private fun open(intent: Intent?) {
        intent ?: return
        // Opened again from the list of recent apps, Android hands over the old request once more.
        val old = intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0
        when (intent.action) {
            Background.OPEN_SESSION -> intent.getStringExtra("session")?.let { model.openSessionById(it, intent.getStringExtra("pc")) }
            TalkTile.TALK -> if (!old) {
                val allowed = checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) == android.content.pm.PackageManager.PERMISSION_GRANTED
                if (allowed) model.talkFromOutside() else micForTalk.launch(android.Manifest.permission.RECORD_AUDIO)
            }
            TalkTile.NEW_CHAT -> if (!old) model.newChatFromOutside()
            Intent.ACTION_SEND, Intent.ACTION_SEND_MULTIPLE -> if (!old) shared(intent)
            else -> return
        }
        intent.action = Intent.ACTION_MAIN // so that it is not done a second time
    }

    /** Takes what another app shared: its words, and the pictures and files it points at. */
    @Suppress("DEPRECATION")
    private fun shared(intent: Intent) {
        val words = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString().orEmpty().trim()
        // A browser shares the address of a page as the text and the name of the page beside it.
        val name = intent.getStringExtra(Intent.EXTRA_SUBJECT).orEmpty().trim()
        val text = if (name.isNotEmpty() && !words.contains(name)) (name + "\n" + words).trim() else words
        val files = ArrayList<android.net.Uri>()
        if (intent.action == Intent.ACTION_SEND_MULTIPLE) {
            intent.getParcelableArrayListExtra<android.net.Uri>(Intent.EXTRA_STREAM)?.let { files += it }
        } else {
            intent.getParcelableExtra<android.net.Uri>(Intent.EXTRA_STREAM)?.let { files += it }
        }
        model.takeShared(text, files.filter { it.scheme == "content" })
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
    if (screen == Screen.Settings) {
        SettingsScreen(model, onBack = { screen = Screen.Chat })
        return
    }
    // The list of earlier chats lies to the left of the chat and is pulled over it.
    val listOpen = screen == Screen.Sessions
    SideDrawer(
        open = listOpen,
        onOpen = { screen = Screen.Sessions },
        onClose = { screen = Screen.Chat },
        onShowing = { model.loadSessions() },
        drawer = {
            SessionsScreen(
                model,
                onBack = { screen = Screen.Chat },
                onOpen = {
                    model.openSession(it)
                    screen = Screen.Chat
                },
            )
        },
    ) {
        ChatScreen(
            model,
            listOpen = listOpen,
            onSessions = { screen = Screen.Sessions },
            onSettings = { screen = Screen.Settings },
        )
    }
}
