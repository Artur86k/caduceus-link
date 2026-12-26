package app.caduceus

import android.Manifest
import android.app.Application
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject

/**
 * What the app does while nobody is looking at it.
 *
 * When you send Hermes something, the chat is put on a watch list. As long as the list is not
 * empty, a small service keeps the app and its link to the PC alive, with the icon Android demands
 * for that. When Hermes finishes, asks for approval or asks a question, and you are not looking at
 * that chat, you get an ordinary notification. Once every watched chat is done the service stops,
 * so the phone holds no connection open when there is nothing to wait for.
 *
 * Everything arrives over the same sealed link as the chat itself. No push service is involved.
 */
object Background {
    const val OPEN_SESSION = "app.caduceus.OPEN_SESSION"
    const val CHANNEL_WORKING = "working"
    const val CHANNEL_ANSWERS = "answers"
    const val CHANNEL_ASKS = "asks"
    const val WORKING_ID = 1

    private class Watch(var title: String, val profile: String)

    private lateinit var app: Context
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val watched = LinkedHashMap<String, Watch>() // touched on the main thread only
    private var started = false
    private var wasOnline = false

    /** True while the app's window is on screen. */
    var foreground = false

    /** The chat the open window shows, or null when no window is alive. Set by the chat screen's model. */
    var uiSession: (() -> String?)? = null

    /** Called when a watched chat finished while the window's model was not the one to see it. */
    var onFinishedElsewhere: ((String) -> Unit)? = null

    private val prefs get() = app.getSharedPreferences("settings", Context.MODE_PRIVATE)

    var enabled: Boolean
        get() = prefs.getBoolean("notify", true)
        set(on) {
            prefs.edit().putBoolean("notify", on).apply()
            if (!on) {
                watched.clear()
                refreshService()
            }
        }

    fun canNotify(): Boolean =
        Build.VERSION.SDK_INT < 33 || ContextCompat.checkSelfPermission(app, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    /** Starts the parts that must outlive the window. Safe to call again. */
    fun init(context: Application): PairingInfo {
        app = context
        val info = Link.init(context)
        if (started) return info
        started = true
        channels()
        scope.launch { Link.events.collect { onEvent(it) } }
        scope.launch {
            Link.state.collect { s ->
                if (s.online && !wasOnline) onOnline()
                wasOnline = s.online
                if (watched.isNotEmpty()) refreshService()
            }
        }
        if (info.paired) scope.launch { runCatching { Link.start() } }
        watchNetwork()
        return info
    }

    private fun watchNetwork() {
        val cm = app.getSystemService(ConnectivityManager::class.java) ?: return
        runCatching {
            cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
                private var last: Network? = null
                override fun onAvailable(network: Network) {
                    val changed = last != null && last != network
                    last = network
                    // Wi-Fi to mobile data or back: the old connection is dead, so dial again at once.
                    if (changed) scope.launch { runCatching { Link.reconnect() } }
                }
            })
        }
    }

    private fun channels() {
        val nm = app.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CHANNEL_WORKING, tr("Hermes is working"), NotificationManager.IMPORTANCE_LOW).apply {
            description = tr("Shown while the app waits for Hermes in the background")
            setShowBadge(false)
        })
        nm.createNotificationChannel(NotificationChannel(CHANNEL_ANSWERS, tr("Answers"), NotificationManager.IMPORTANCE_DEFAULT).apply {
            description = tr("Hermes finished an answer")
        })
        nm.createNotificationChannel(NotificationChannel(CHANNEL_ASKS, tr("Approvals and questions"), NotificationManager.IMPORTANCE_HIGH).apply {
            description = tr("Hermes needs your decision to continue")
        })
    }

    // ---- the watch list ----

    /** Hermes started working on something in this chat. */
    fun watch(session: String, title: String, profile: String = "") {
        if (!enabled) return
        val w = watched.getOrPut(session) { Watch(title, profile) }
        if (title.isNotBlank()) w.title = title
        refreshService()
    }

    /** The chat needs no more watching, for example because its answer was read on screen. */
    fun done(session: String) {
        if (watched.remove(session) != null) refreshService()
    }

    fun watching(): List<String> = watched.values.map { it.title.ifBlank { tr("Chat") } }

    /**
     * The app goes over to another PC. The chats watched so far are on the PC that is left, and
     * nothing is heard of them from now on. A question of theirs can no longer be answered from
     * its notification, so those are taken away; a finished answer stays and leads back to its PC.
     */
    fun forgetAll() {
        val nm = app.getSystemService(NotificationManager::class.java)
        for (session in watched.keys) nm.cancel(session.hashCode() xor 0x5a5a)
        watched.clear()
        refreshService()
    }

    private fun refreshService() {
        if (watched.isEmpty()) {
            app.stopService(Intent(app, WaitService::class.java))
            return
        }
        if (WaitService.running) {
            post(WORKING_ID, workingNotification(app)) // only the text changed
            return
        }
        // Android lets an app start such a service only while it is on screen. A chat joins the
        // list when you press send, so that holds; if it ever does not, the app simply goes on
        // without the service and notifies as long as Android keeps it alive.
        runCatching { ContextCompat.startForegroundService(app, Intent(app, WaitService::class.java)) }
    }

    private fun visible(session: String) = foreground && uiSession?.invoke() == session

    // ---- what happens ----

    private fun onEvent(e: JSONObject) {
        val session = e.str("session_id")
        val watch = watched[session] ?: return
        val p = e.optJSONObject("payload") ?: JSONObject()
        when (e.str("type")) {
            "session.info" -> cleanTitle(p.str("title")).takeIf { it.isNotEmpty() && it != tr("Photo") }?.let { watch.title = it }
            "message.complete" -> finished(session, p.str("text"))
            "approval.request" -> if (!visible(session)) {
                notifyAsk(
                    session, watch.title, tr("Hermes asks for permission"),
                    listOf(p.str("description"), p.str("command")).filter { it.isNotBlank() }.joinToString(": "),
                    approval = p,
                )
            }
            "clarify.request" -> if (!visible(session)) notifyAsk(session, watch.title, "Hermes has a question", p.str("question"), approval = null)
        }
    }

    /** A watched chat's answer is complete. [text] is the answer as Hermes sent it. */
    fun finished(session: String, text: String) {
        val watch = watched[session] ?: return
        if (!visible(session)) notifyAnswer(session, watch.title, text)
        done(session)
    }

    /** After a reconnect: ask Hermes about each watched chat the window is not looking after itself. */
    private fun onOnline() {
        val ui = uiSession?.invoke()
        for (session in watched.keys.toList()) {
            if (session == ui) continue // the window's model reopens its own chat and reports back
            if (session.startsWith("raw-")) { // an answer of the model alone does not outlive its connection
                done(session)
                continue
            }
            scope.launch {
                val r = runCatching { Link.call("session.resume", JSONObject().put("session_id", session).forAgent(watched[session]?.profile ?: return@launch), 180) }.getOrNull() ?: return@launch
                if (!r.optBoolean("running")) {
                    finished(session, lastAnswer(r.optJSONArray("messages")))
                    onFinishedElsewhere?.invoke(session)
                }
            }
        }
    }

    private fun lastAnswer(messages: JSONArray?): String {
        if (messages == null) return ""
        for (i in messages.length() - 1 downTo 0) {
            val m = messages.optJSONObject(i) ?: continue
            if (m.str("role") == "assistant" && m.opt("content") is String && m.str("content").isNotBlank()) return m.str("content")
            if (m.str("role") == "user") {
                if (m.opt("content") is String && AppModel.isSummary(m.str("content"))) continue // Hermes's own summary
                break
            }
        }
        return ""
    }

    // ---- notifications ----

    private fun openIntent(session: String): PendingIntent {
        val i = Intent(app, MainActivity::class.java).setAction(OPEN_SESSION).putExtra("session", session).putExtra("pc", Pcs.active(app))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(app, session.hashCode(), i, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    }

    private fun plain(text: String) = withoutMediaLines(text)
        .replace(Regex("(?s)```.*?```"), " (code) ")
        .let { Maths.plainText(it) }
        .replace(Regex("[*_#`>|]"), "")
        .replace(Regex("\\s+"), " ").trim()

    private fun post(id: Int, n: Notification) {
        if (!canNotify()) return
        runCatching { app.getSystemService(NotificationManager::class.java).notify(id, n) }
    }

    private fun notifyAnswer(session: String, title: String, text: String) {
        val body = plain(text).ifEmpty { tr("The answer is ready.") }
        post(
            session.hashCode(),
            NotificationCompat.Builder(app, CHANNEL_ANSWERS)
                .setSmallIcon(R.drawable.ic_chat_add)
                .setContentTitle(title.ifBlank { tr("Hermes answered") })
                .setContentText(body)
                .setStyle(NotificationCompat.BigTextStyle().bigText(body.take(600)))
                .setContentIntent(openIntent(session))
                .setAutoCancel(true)
                .setCategory(NotificationCompat.CATEGORY_MESSAGE)
                .build(),
        )
    }

    private fun notifyAsk(session: String, title: String, what: String, detail: String, approval: JSONObject?) {
        val id = session.hashCode() xor 0x5a5a
        val b = NotificationCompat.Builder(app, CHANNEL_ASKS)
            .setSmallIcon(R.drawable.ic_chat_add)
            .setContentTitle(what)
            .setContentText(detail.ifBlank { title })
            .setSubText(title.ifBlank { null })
            .setStyle(NotificationCompat.BigTextStyle().bigText(detail.take(600)))
            .setContentIntent(openIntent(session))
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_MESSAGE)
        if (approval != null) {
            fun action(choice: String): PendingIntent {
                val i = Intent(app, AnswerReceiver::class.java).setAction("app.caduceus.ANSWER_$choice")
                    .putExtra("session", session).putExtra("profile", watched[session]?.profile.orEmpty()).putExtra("prompt", approval.str("prompt_id")).putExtra("choice", choice)
                    .putExtra("notification", id).putExtra("pc", Pcs.active(app))
                if (!approval.isNull("execution_generation")) i.putExtra("generation", approval.optLong("execution_generation"))
                return PendingIntent.getBroadcast(app, id + choice.hashCode(), i, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
            }
            b.addAction(0, tr("Allow once"), action("once")).addAction(0, tr("Deny"), action("deny"))
        }
        post(id, b.build())
    }

    /** Removes the notifications of a chat that is now on screen. */
    fun clear(session: String) {
        val nm = app.getSystemService(NotificationManager::class.java)
        nm.cancel(session.hashCode())
        nm.cancel(session.hashCode() xor 0x5a5a)
    }

    internal fun workingNotification(context: Context): Notification {
        val titles = watching()
        val open = PendingIntent.getActivity(
            context, 0, Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val state = Link.state.value
        val text = when {
            !state.online -> tr("Reconnecting to the PC")
            titles.size == 1 -> titles[0]
            else -> tr("%d chats", titles.size)
        }
        return NotificationCompat.Builder(context, CHANNEL_WORKING)
            .setSmallIcon(R.drawable.ic_chat_add)
            .setContentTitle(tr("Hermes is working"))
            .setContentText(text)
            .setContentIntent(open)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .build()
    }
}

/** Keeps the app alive while Hermes works on something you are waiting for. It does nothing else. */
class WaitService : Service() {
    companion object {
        @Volatile
        var running = false
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        running = false
        super.onDestroy()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val n = Background.workingNotification(this)
        try {
            if (Build.VERSION.SDK_INT >= 34) {
                startForeground(Background.WORKING_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_REMOTE_MESSAGING)
            } else {
                startForeground(Background.WORKING_ID, n)
            }
            running = true
        } catch (e: Exception) {
            stopSelf() // Android refused, for example because the app is not on screen
        }
        if (Background.watching().isEmpty()) stopSelf()
        return START_NOT_STICKY
    }
}

/** The Allow and Deny buttons on an approval notification. */
class AnswerReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val session = intent.getStringExtra("session") ?: return
        val prompt = intent.getStringExtra("prompt") ?: return
        val choice = intent.getStringExtra("choice") ?: return
        context.getSystemService(NotificationManager::class.java).cancel(intent.getIntExtra("notification", 0))
        // The question came from a PC that is not the one in use now: the answer would go to the wrong PC.
        if (intent.hasExtra("pc") && intent.getStringExtra("pc") != Pcs.active(context)) return
        val pending = goAsync()
        CoroutineScope(Dispatchers.Main.immediate).launch {
            val p = JSONObject().put("session_id", session).put("prompt_id", prompt).put("choice", choice)
            if (intent.hasExtra("generation")) p.put("execution_generation", intent.getLongExtra("generation", 0))
            runCatching { Link.call("approval.respond", p.forAgent(intent.getStringExtra("profile").orEmpty()), 30) }
            pending.finish()
        }
    }
}

class App : Application() {
    override fun onCreate() {
        super.onCreate()
        runCatching { Lang.load(this) }
        runCatching { Background.init(this) }
    }
}
