package app.caduceus

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.painter.Painter
import androidx.compose.ui.graphics.vector.rememberVectorPainter
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.ui.semantics.Role
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import kotlinx.coroutines.launch
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Edit
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import java.io.File
import kotlinx.coroutines.flow.collectLatest
import androidx.compose.ui.input.nestedscroll.nestedScroll

/**
 * A small round button that floats above the chat. All buttons on the chat screen are this one,
 * so their size is set in a single place.
 */
@OptIn(androidx.compose.foundation.ExperimentalFoundationApi::class)
@Composable
fun FloatButton(
    painter: Painter,
    description: String,
    modifier: Modifier = Modifier,
    filled: Boolean = false,
    enabled: Boolean = true,
    tint: Color? = null,
    onLongClick: (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    val scale = ThemeState.controlScale
    Box(
        modifier
            .size(BUTTON * scale)
            .alpha(if (enabled) 1f else 0.4f)
            .shadow(3.dp, CircleShape)
            .clip(CircleShape)
            .background(if (filled) scheme.primary else scheme.surfaceContainerHighest.copy(alpha = 0.94f))
            .combinedClickable(enabled = enabled, onClick = onClick, onLongClick = onLongClick),
        contentAlignment = Alignment.Center,
    ) {
        Icon(painter, description, Modifier.size(BUTTON_ICON * scale), tint = tint ?: if (filled) scheme.onPrimary else scheme.onSurface)
    }
}

// The smallest size of the round buttons. The setting "Buttons and message field" makes them larger.
private val BUTTON = 32.dp
private val BUTTON_ICON = 17.dp

/** A small button under a message: read aloud, copy, answer again, change. */
@Composable
private fun SmallAction(painter: Painter, description: String, onClick: () -> Unit) {
    val scale = ThemeState.controlScale
    IconButton(onClick = onClick, modifier = Modifier.size(26.dp * scale)) {
        Icon(painter, description, modifier = Modifier.size(15.dp * scale), tint = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/** Puts text on the clipboard. Android 13 and later show that themselves; older ones are told here. */
fun copyOut(context: android.content.Context, text: String) {
    runCatching {
        val board = context.getSystemService(android.content.Context.CLIPBOARD_SERVICE) as android.content.ClipboardManager
        board.setPrimaryClip(android.content.ClipData.newPlainText("", text))
        if (android.os.Build.VERSION.SDK_INT < 33) android.widget.Toast.makeText(context, tr("Copied"), android.widget.Toast.LENGTH_SHORT).show()
    }
}

/** Beginnings of messages for an empty chat. A tap puts one into the message field, to be completed there. */
private val STARTERS = listOf(
    "What can you do?", "Explain in simple words:", "Help me write", "Summarise this:", "Give me ideas for", "Translate into English:",
)

/** One more for Hermes, which can look things up. The model alone cannot. */
private const val STARTER_WEB = "Search the web for"

@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun Starters(model: AppModel) {
    val scheme = MaterialTheme.colorScheme
    val offered = remember(model.newChats, model.chatKind) {
        (STARTERS + if (model.chatKind == ChatKind.Raw) emptyList() else listOf(STARTER_WEB)).shuffled().take(4)
    }
    androidx.compose.foundation.layout.FlowRow(
        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for (beginning in offered) {
            val words = tr(beginning)
            Surface(
                onClick = { model.draft = if (words.endsWith("?") || words.endsWith("？")) words else "$words " },
                shape = RoundedCornerShape(16.dp),
                color = scheme.surfaceContainerHigh,
                border = BorderStroke(1.dp, scheme.outlineVariant),
            ) {
                Text(
                    words,
                    maxLines = 1,
                    style = MaterialTheme.typography.bodyMedium,
                    color = scheme.onSurface,
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                )
            }
        }
    }
}

@Composable
fun ChatScreen(model: AppModel, listOpen: Boolean, onSessions: () -> Unit, onSettings: () -> Unit) {
    // One way of saving for everything in the chat: pictures, audio clips, pages and files.
    androidx.compose.runtime.CompositionLocalProvider(LocalSaver provides rememberSaver()) { ChatBody(model, listOpen, onSessions, onSettings) }
}

@Composable
private fun ChatBody(model: AppModel, listOpen: Boolean, onSessions: () -> Unit, onSettings: () -> Unit) {
    // Going back from a chat shows the list of chats. Going back from the list leaves the app.
    androidx.activity.compose.BackHandler(enabled = !listOpen, onBack = onSessions)
    val link by Link.state.collectAsState()
    val list = rememberLazyListState()
    val jumpScope = androidx.compose.runtime.rememberCoroutineScope()
    var finding by remember(model.sessionId) { mutableStateOf(false) }
    val snackbar = remember { SnackbarHostState() }
    var follow by remember { mutableStateOf(true) }
    if (finding) FindInChat(model.items, dismiss = { finding = false }) { index ->
        finding = false
        follow = false
        jumpScope.launch { list.scrollToItem(index) }
    }
    var zoomed by remember { mutableStateOf<File?>(null) }
    val density = LocalDensity.current
    var topPx by remember { mutableStateOf(0) }
    var bottomPx by remember { mutableStateOf(0) }
    val background = MaterialTheme.colorScheme.background

    LaunchedEffect(model.message) {
        model.message?.let {
            snackbar.showSnackbar(it)
            model.message = null
        }
    }

    // The newest words stay in view while the chat stands at its end. The reader's own movement
    // decides, at once and not only when the list has come to rest, because a fast model adds lines
    // while the list is still settling: moving towards older text lets go of the end, so an answer
    // that is still being written can be read from any place, and reaching the end takes hold of
    // it again. The keyboard opening or new text arriving does not change that choice. Only the
    // finger and the slide it starts come through here; the app's own jumps to the end do not.
    val nearPx = with(density) { 64.dp.roundToPx() }
    val reader = remember(list, nearPx) {
        object : androidx.compose.ui.input.nestedscroll.NestedScrollConnection {
            override fun onPreScroll(
                available: androidx.compose.ui.geometry.Offset,
                source: androidx.compose.ui.input.nestedscroll.NestedScrollSource,
            ): androidx.compose.ui.geometry.Offset {
                if (available.y > 0.5f) follow = false // towards older text
                return androidx.compose.ui.geometry.Offset.Zero
            }

            override fun onPostScroll(
                consumed: androidx.compose.ui.geometry.Offset,
                available: androidx.compose.ui.geometry.Offset,
                source: androidx.compose.ui.input.nestedscroll.NestedScrollSource,
            ): androidx.compose.ui.geometry.Offset {
                if ((consumed.y < 0f || available.y < 0f) && list.atEnd(nearPx)) follow = true // towards the end, and there
                return androidx.compose.ui.geometry.Offset.Zero
            }
        }
    }
    // A list that was let go and comes to rest at its end, however it got there, follows again.
    LaunchedEffect(list) {
        androidx.compose.runtime.snapshotFlow { list.isScrollInProgress }.collectLatest { moving ->
            if (!moving && !follow) {
                kotlinx.coroutines.delay(120)
                if (list.atEnd(nearPx)) follow = true
            }
        }
    }
    // The reader is somewhere else in the chat and there is more below.
    val away by remember { androidx.compose.runtime.derivedStateOf { !follow && list.canScrollForward } }
    val count = model.items.size
    val tail = (model.items.lastOrNull() as? AssistantItem)?.let { it.text.length + it.thinking.length } ?: 0
    val viewport by remember { androidx.compose.runtime.derivedStateOf { list.layoutInfo.viewportSize.height } }
    // A thumbnail can grow after the footer was reached, without any text changing.
    // Re-align only while following, never while the reader is scrolling back.
    val below by remember(list) {
        androidx.compose.runtime.derivedStateOf { follow && list.canScrollForward && !list.isScrollInProgress }
    }
    LaunchedEffect(count, tail, model.busy, viewport, model.sessionId, bottomPx, follow, below) {
        if (follow && count > 0 && !list.isScrollInProgress) list.scrollToItem(count)
    }

    // The chat fills the whole screen. The title, the buttons and the message field float above it,
    // and the text fades out as it slides under them.
    Box(Modifier.fillMaxSize().background(background).imePadding()) {
        // The newest message of the user can be changed, and the answer to it written again.
        val redoKey = model.redoable?.key
        val redoAnswer = if (redoKey != null) (model.items.lastOrNull() as? AssistantItem)?.key else null
        LazyColumn(
            state = list,
            modifier = Modifier.fillMaxSize().nestedScroll(reader),
            contentPadding = PaddingValues(
                start = 12.dp, end = 12.dp,
                top = with(density) { topPx.toDp() }, bottom = with(density) { bottomPx.toDp() },
            ),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            items(model.items, key = { it.key }) { item ->
                ItemView(item, model, edit = item.key == redoKey, again = item.key == redoAnswer, onZoom = { zoomed = it }, onFind = { finding = true })
            }
            item(key = "footer") { Footer(model) }
        }
        // An empty chat says what it is for and offers a few beginnings. Drawn after the list, which
        // fills the screen and would otherwise take the taps meant for them.
        if (model.items.isEmpty() && !model.loading) {
         // They stay in the room between the title and the message field. With the keyboard open on
         // a short screen that room is small: then they scroll instead of sliding under the title.
         Box(
             Modifier.fillMaxSize().padding(top = with(density) { topPx.toDp() }, bottom = with(density) { bottomPx.toDp() }),
             contentAlignment = Alignment.Center,
         ) {
          Column(
              Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 32.dp, vertical = 8.dp),
              horizontalAlignment = Alignment.CenterHorizontally,
              verticalArrangement = Arrangement.spacedBy(16.dp),
          ) {
            Text(
                if (!link.online) tr("Waiting for the connection to %s.", model.pairing.pc.ifEmpty { tr("the PC") })
                else if (model.temporary && model.chatKind == ChatKind.Raw) tr("Temporary chat with the model alone. Nothing of it is kept on the phone or on the PC.")
                else if (model.temporary) tr("Temporary chat. Hermes works without its notes about you, and the chat is erased from the PC when you leave it.")
                else if (model.chatKind == ChatKind.Raw) tr("Talk to the model alone. No tools and no memory. This chat stays on the phone.")
                else if (model.chatKind == ChatKind.Clean) tr("Hermes without its notes about you. Type, send a picture, or tap the microphone.")
                else if (link.online) tr("Ask Hermes anything.\nType, send a picture, or tap the microphone.")
                else tr("Waiting for the connection to %s.", model.pairing.pc.ifEmpty { tr("the PC") }),
                textAlign = TextAlign.Center,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                style = MaterialTheme.typography.bodyLarge,
            )
            if (link.online && model.starters && !model.talkOn && !model.busy && !model.recording) Starters(model)
          }
         }
        }
        if (model.loading) CircularProgressIndicator(Modifier.align(Alignment.Center))

        // With several PCs paired, a swipe along the top bar goes over to the next or the previous
        // one. Only here: in the chat itself a sideways swipe is too easily made by chance, and
        // going over to another PC leaves the chat. The title follows the finger a little, and
        // hardly at all on the side where no PC is left.
        val pull = remember { androidx.compose.animation.core.Animatable(0f) }
        val pullScope = androidx.compose.runtime.rememberCoroutineScope()
        val haptic = androidx.compose.ui.platform.LocalHapticFeedback.current
        val stepPx = with(density) { 56.dp.toPx() }
        val pcSwipe = if (model.pcs.size < 2) Modifier else Modifier.pointerInput(stepPx) {
            var moved = 0f
            detectHorizontalDragGestures(
                onDragStart = { moved = 0f },
                onDragCancel = { pullScope.launch { pull.animateTo(0f) } },
                onDragEnd = {
                    pullScope.launch { pull.animateTo(0f) }
                    val at = model.pcs.indexOfFirst { it.id == model.pcId }
                    val to = if (moved <= -stepPx) at + 1 else if (moved >= stepPx) at - 1 else at
                    if (at >= 0 && to != at && to in model.pcs.indices && !model.pcBusy) {
                        if (model.busy) {
                            model.message = tr("Wait for the answer or stop it before switching to another PC.")
                        } else {
                            haptic.performHapticFeedback(androidx.compose.ui.hapticfeedback.HapticFeedbackType.LongPress)
                            model.usePc(model.pcs[to].id)
                        }
                    }
                },
            ) { change, amount ->
                change.consume()
                moved += amount
                val at = model.pcs.indexOfFirst { it.id == model.pcId }
                val free = if (moved < 0) at < model.pcs.lastIndex else at > 0
                pullScope.launch { pull.snapTo((moved * if (free) 0.5f else 0.12f).coerceIn(-stepPx, stepPx)) }
            }
        }
        Box(
            Modifier.align(Alignment.TopCenter).fillMaxWidth().onSizeChanged { topPx = it.height }
                .background(Brush.verticalGradient(0f to background.copy(alpha = 0.92f), 0.28f to background.copy(alpha = 0.6f), 0.62f to background.copy(alpha = 0.3f), 1f to Color.Transparent))
                .then(pcSwipe)
                .statusBarsPadding().padding(start = 10.dp, end = 10.dp, top = 6.dp, bottom = 22.dp),
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                // The title floats in a pill of its own, like the buttons, so it stays readable over the chat.
                Box(Modifier.weight(1f)) {
                    // A tap on the title shows the model of the chat, and for a new chat lets one be picked.
                    var picking by remember { mutableStateOf(false) }
                    if (picking) ModelPicker(model) { picking = false }
                    Column(
                        Modifier.graphicsLayer { translationX = pull.value }
                            .shadow(3.dp, RoundedCornerShape(16.dp)).clip(RoundedCornerShape(16.dp))
                            .clickable(onClickLabel = tr("Choose the model")) {
                                picking = true
                                model.loadModels(force = true)
                            }
                            .background(MaterialTheme.colorScheme.surfaceContainerHighest.copy(alpha = 0.94f))
                            .padding(horizontal = 12.dp, vertical = 5.dp),
                    ) {
                        Text(
                            model.title.ifEmpty { tr("New chat") },
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            color = MaterialTheme.colorScheme.onSurface,
                            style = MaterialTheme.typography.titleSmall,
                        )
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            StatusLine(link, model.pairing.pc, Modifier.weight(1f, fill = false))
                            if (model.pcs.size in 2..8) PcDots(model.pcs.indexOfFirst { it.id == model.pcId }, model.pcs.size)
                        }
                        if (model.chatKind != ChatKind.Hermes || model.chatProfile.isNotEmpty() || model.agentName("") != "Hermes") {
                            Text(
                                if (model.temporary) tr("Temporary chat") + " · " + (if (model.chatKind == ChatKind.Raw) tr("Model only") else "Hermes")
                                else if (model.chatKind == ChatKind.Raw) tr("Model only") else model.agentName(model.chatProfile),
                                maxLines = 1,
                                color = MaterialTheme.colorScheme.primary,
                                style = MaterialTheme.typography.labelSmall,
                            )
                        }
                        model.shownModel?.let { ModelLine(it, model.modelOpen) }
                    }
                }
                // Stay with the current agent on a tap. Long press to switch.
                Box {
                    var kinds by remember { mutableStateOf(false) }
                    FloatButton(painterResource(R.drawable.ic_chat_add), tr("New chat"), onLongClick = { model.discoverAgents(); kinds = true }) {
                        if (model.temporary || model.chatKind == ChatKind.Raw) model.newChat()
                        else model.newChat(model.chatKind, profile = model.chatProfile)
                    }
                    DropdownMenu(expanded = kinds, onDismissRequest = { kinds = false }) {
                        for (agent in model.agents) {
                            DropdownMenuItem(
                                text = {
                                    Column(Modifier.width(250.dp)) {
                                        Text(agent.label, style = MaterialTheme.typography.titleSmall)
                                        Text(
                                            when (agent.id) {
                                                "" -> tr("Tools, memory and skills, as usual.")
                                                "clean" -> tr("Tools, but none of Hermes's notes about you and no learned skills.")
                                                else -> tr("New chat with %s", agent.label)
                                            },
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                    }
                                },
                                onClick = {
                                    kinds = false
                                    model.newChat(agentKind(agent.id), profile = agent.id)
                                },
                            )
                        }
                        for ((kind, name, what) in listOf(
                            Triple(ChatKind.Raw to false, tr("Model only"), tr("Straight to the model: no tools and no memory. Kept on this phone only.")),
                            Triple(ChatKind.Clean to true, tr("Temporary chat"), tr("Hermes with its tools, but without its notes about you. In no list, and erased from the PC when you leave it.")),
                            Triple(ChatKind.Raw to true, tr("Temporary chat, model only"), tr("Straight to the model. Nothing is kept anywhere.")),
                        )) {
                            if (kind == (ChatKind.Clean to true)) androidx.compose.material3.HorizontalDivider()
                            DropdownMenuItem(
                                text = {
                                    Column(Modifier.width(250.dp)) {
                                        Text(name, style = MaterialTheme.typography.titleSmall)
                                        Text(what, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                    }
                                },
                                onClick = {
                                    kinds = false
                                    model.newChat(kind.first, kind.second)
                                },
                            )
                        }
                    }
                }
                FloatButton(painterResource(R.drawable.ic_history), tr("Earlier chats"), onClick = onSessions)
                FloatButton(
                    painterResource(if (model.speakReplies) R.drawable.ic_volume else R.drawable.ic_volume_off),
                    if (model.speakReplies) tr("Replies are read aloud") else tr("Replies are not read aloud"),
                    tint = if (model.speakReplies) MaterialTheme.colorScheme.primary else null,
                ) { model.toggleSpeakReplies() }
                FloatButton(rememberVectorPainter(Icons.Filled.Settings), tr("Settings"), onClick = onSettings)
            }
        }

        Box(
            Modifier.align(Alignment.BottomCenter).fillMaxWidth().onSizeChanged { bottomPx = it.height }
                .background(Brush.verticalGradient(0f to Color.Transparent, 0.5f to background.copy(alpha = 0.35f), 1f to background.copy(alpha = 0.7f)))
                .navigationBarsPadding().padding(top = 22.dp),
        ) {
            InputBar(model, link.online, onSent = { follow = true })
        }
        // One tap back to the newest words, for a reader who is somewhere else in the chat.
        if (away) {
            FloatButton(
                rememberVectorPainter(Icons.Filled.KeyboardArrowDown), tr("Go to the newest message"),
                modifier = Modifier.align(Alignment.BottomEnd).padding(end = 14.dp, bottom = with(density) { bottomPx.toDp() } + 6.dp),
            ) { follow = true }
        }
        SnackbarHost(snackbar, Modifier.align(Alignment.BottomCenter).padding(bottom = with(density) { bottomPx.toDp() }))
    }

    zoomed?.let { file -> PictureViewer(file) { zoomed = null } }

    if (model.cloudAsk) {
        val m = model.shownModel
        AlertDialog(
            onDismissRequest = { model.cloudAsk = false },
            title = { Text(tr("Use a cloud model?")) },
            text = {
                Text(
                    if (m != null && m.local == false) {
                        tr("This chat runs on %1\$s, a model of %2\$s that is not on your PC. What you write, say and send in this chat goes to that service.", m.model, m.providerName)
                    } else {
                        tr("Models that run outside your PC are hidden. To see them, turn on \"Allow cloud models\" in the settings.")
                    },
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    model.changeCloudModels(true)
                    model.cloudAsk = false
                }) { Text(tr("Allow cloud models")) }
            },
            dismissButton = { TextButton(onClick = { model.cloudAsk = false }) { Text(tr("Not now")) } },
        )
    }
}

/** A word on where a model runs, to follow its name. */
private fun place(m: ModelChoice): String = when (m.local) {
    true -> " · " + tr("local")
    false -> " · " + tr("cloud")
    null -> ""
}

/** The model of the chat, under its title. The small arrow says that another can still be picked. */
@Composable
private fun ModelLine(m: ModelChoice, open: Boolean) {
    val color = if (m.local == false) MaterialTheme.colorScheme.tertiary else MaterialTheme.colorScheme.onSurfaceVariant
    // A long name is cut short, never the word on where the model runs: with large text there is little room.
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(
            m.model,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            color = color,
            style = MaterialTheme.typography.labelSmall,
            modifier = Modifier.weight(1f, fill = false),
        )
        Text(
            place(m) + if (open) "  ▾" else "",
            maxLines = 1,
            softWrap = false,
            color = color,
            style = MaterialTheme.typography.labelSmall,
        )
    }
}

/** The models Hermes offers. One is picked for a new chat; a chat that has begun only names its own. */
@Composable
private fun ModelPicker(model: AppModel, onClose: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    val list = model.modelList
    val shown = model.shownModel
    AlertDialog(
        onDismissRequest = onClose,
        title = { Text(tr("Model")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                ModelStatusBlock(model)
                if (model.chatKind == ChatKind.Raw) {
                    Text(tr("This chat goes straight to the model on your PC, past Hermes."))
                    Text(
                        tr("It uses the model you picked for new chats, when that one runs on your PC. Otherwise the PC takes a model of its own."),
                        style = MaterialTheme.typography.bodySmall,
                        color = scheme.onSurfaceVariant,
                        modifier = Modifier.padding(top = 6.dp),
                    )
                } else if (!model.modelOpen) {
                    Text(
                        if (shown != null) tr("This chat runs on %s. A chat keeps the model it began with. To use another model, start a new chat.", shown.model + place(shown))
                        else tr("A chat keeps the model it began with. To use another model, start a new chat."),
                    )
                } else {
                    Text(
                        tr("For this new chat and the chats you start after it."),
                        style = MaterialTheme.typography.bodySmall,
                        color = scheme.onSurfaceVariant,
                        modifier = Modifier.padding(bottom = 4.dp),
                    )
                    ModelRow(tr("As set in Hermes"), list.standard?.let { it.model + place(it) }.orEmpty(), model.pickedModel == null) {
                        model.pickModel(null)
                        onClose()
                    }
                    // The models on the PC come first.
                    val offered = list.all.filter { it.local == true || model.cloudModels }.sortedBy { it.local != true }
                    for (models in offered.groupBy { it.provider }.values) {
                        androidx.compose.material3.HorizontalDivider(Modifier.padding(vertical = 4.dp))
                        Text(
                            models.first().providerName + place(models.first()),
                            style = MaterialTheme.typography.labelMedium,
                            color = if (models.first().local == false) scheme.tertiary else scheme.onSurfaceVariant,
                            modifier = Modifier.padding(top = 4.dp, bottom = 2.dp),
                        )
                        for (m in models) {
                            ModelRow(m.model, "", model.pickedModel == m) {
                                model.pickModel(m)
                                onClose()
                            }
                        }
                    }
                    if (!model.cloudModels && list.all.any { it.local != true }) {
                        androidx.compose.material3.HorizontalDivider(Modifier.padding(vertical = 4.dp))
                        Text(
                            tr("Models that run outside your PC are hidden. To see them, turn on \"Allow cloud models\" in the settings."),
                            style = MaterialTheme.typography.bodySmall,
                            color = scheme.onSurfaceVariant,
                        )
                    }
                    if (model.modelsLoading && list.all.isEmpty()) CircularProgressIndicator(Modifier.padding(12.dp).size(24.dp))
                    model.modelsError?.let {
                        Text(tr("The list of models could not be read: %s", it), style = MaterialTheme.typography.bodySmall, color = scheme.error)
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = onClose) { Text(tr("Close")) } },
    )
}

/** Memory in gigabytes, from MiB: 10.5 */
private fun gigabytes(mb: Int): String = String.format(Lang.locale, "%.1f", mb / 1024.0)

/**
 * How the model on the PC is doing: in memory or put away, answering somebody or idle, and how
 * full the graphics card is. Asked every few seconds while it is on screen. Nothing is sent to
 * the model for it. A chat on a cloud model, and a PC program too old to tell, show nothing.
 */
@Composable
private fun ModelStatusBlock(model: AppModel) {
    LaunchedEffect(Unit) {
        while (true) {
            model.loadModelStatus()
            kotlinx.coroutines.delay(3000)
        }
    }
    val st = model.modelStatus ?: return
    val scheme = MaterialTheme.colorScheme
    Surface(color = scheme.surfaceContainerHigh, shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth().padding(bottom = 10.dp)) {
        Column(Modifier.padding(horizontal = 12.dp, vertical = 9.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text(tr("On the PC now"), style = MaterialTheme.typography.labelMedium, color = scheme.onSurfaceVariant)
            if (st.model.isNotEmpty()) Text(st.model, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            val state = when (st.state) {
                "loaded" -> tr("In memory, ready to answer")
                "asleep" -> tr("Put away to free memory. The next answer waits until it is loaded again.")
                "loading" -> tr("Being loaded into memory")
                "off" -> tr("The model server does not answer")
                else -> ""
            }
            if (state.isNotEmpty()) Text(state, style = MaterialTheme.typography.bodySmall)
            val work = when {
                st.running > 0 && st.waiting > 0 -> tr("Answering a request now, %d more waiting", st.waiting)
                st.running > 0 -> tr("Answering a request now")
                st.running == 0 && st.state == "loaded" -> tr("Idle")
                else -> ""
            }
            if (work.isNotEmpty()) Text(work, style = MaterialTheme.typography.bodySmall)
            for (card in st.gpus) {
                Text(
                    tr("Graphics memory: %s of %s GB in use", gigabytes(card.usedMb), gigabytes(card.totalMb)) + if (st.gpus.size > 1) " · " + card.name else "",
                    style = MaterialTheme.typography.bodySmall,
                    color = scheme.onSurfaceVariant,
                )
            }
        }
    }
}

@Composable
private fun ModelRow(name: String, note: String, chosen: Boolean, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp)).clickable(onClick = onClick).padding(horizontal = 4.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        if (chosen) Icon(Icons.Filled.Check, tr("Chosen"), Modifier.size(20.dp), tint = MaterialTheme.colorScheme.primary) else Spacer(Modifier.size(20.dp))
        Column(Modifier.weight(1f)) {
            Text(name, style = MaterialTheme.typography.bodyLarge)
            if (note.isNotEmpty()) Text(note, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/** The time of day, with the date added for anything that is not from today. */
fun clock(ms: Long): String {
    val day = 24L * 3600 * 1000
    val zone = java.util.TimeZone.getDefault()
    val today = (System.currentTimeMillis() + zone.getOffset(System.currentTimeMillis())) / day == (ms + zone.getOffset(ms)) / day
    return java.text.SimpleDateFormat(if (today) "HH:mm:ss" else "d MMM, HH:mm", Lang.locale).format(java.util.Date(ms))
}

/** Whether the end of the list is in view, give or take [slackPx]: new lines may have come in while it was sliding. */
private fun androidx.compose.foundation.lazy.LazyListState.atEnd(slackPx: Int): Boolean {
    if (!canScrollForward) return true
    val info = layoutInfo
    val last = info.visibleItemsInfo.lastOrNull() ?: return true
    if (last.index < info.totalItemsCount - 1) return false
    return last.offset + last.size - (info.viewportEndOffset - info.afterContentPadding) <= slackPx
}

/** A speed for reading: 7.4 below ten, whole numbers from there. */
fun speed(perSecond: Double): String = String.format(Lang.locale, if (perSecond < 10) "%.1f" else "%.0f", perSecond)

/** A length of time in plain words: 8 s, 2 min 05 s, 1 h 03 min. */
fun span(ms: Long): String {
    val s = (ms + 500) / 1000
    return when {
        s < 60 -> tr("%d s", s)
        s < 3600 -> tr("%d min %02d s", s / 60, s % 60)
        else -> tr("%d h %02d min", s / 3600, s % 3600 / 60)
    }
}

/** The current time, refreshed every second while [active]. */
@Composable
private fun ticking(active: Boolean): Long = androidx.compose.runtime.produceState(System.currentTimeMillis(), active) {
    while (active) {
        value = System.currentTimeMillis()
        kotlinx.coroutines.delay(1000)
    }
}.value

@Composable
private fun TimeNote(text: String) {
    Text(text, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
private fun StatusLine(link: LinkState, pc: String, modifier: Modifier = Modifier) {
    val name = pc.ifEmpty { tr("the PC") }
    val (color, text) = when (link.state) {
        "online" -> Color(0xFF2E9E5B) to tr("Connected to %s", name)
        "connecting" -> Color(0xFFE0A030) to tr("Connecting to %s", name)
        "offline" -> MaterialTheme.colorScheme.error to tr("Offline: %s", link.detail.ifEmpty { tr("no connection") })
        else -> MaterialTheme.colorScheme.outline to tr("Not connected")
    }
    Row(modifier, verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(8.dp).clip(CircleShape).background(color))
        Text(
            "  $text",
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** One dot for each paired PC, the one in use marked: a swipe along the top bar goes to its neighbours. */
@Composable
private fun PcDots(at: Int, count: Int) {
    Row(Modifier.padding(start = 10.dp), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
        for (n in 0 until count) {
            Box(
                Modifier.size(5.dp).clip(CircleShape)
                    .background(if (n == at) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.35f)),
            )
        }
    }
}

@Composable
private fun Footer(model: AppModel) {
    if (model.pendingQuestion != null) return
    val last = model.items.lastOrNull()
    val quiet = model.busy && !((last as? AssistantItem)?.streaming == true) && !(last is ToolItem && !last.done) &&
        !(last is ApprovalItem && last.answer == null) && !(last is QuestionItem && !last.answered)
    val timed = model.busy && model.showTimes && model.turnStarted > 0
    // What goes on before an answer begins, so that a long wait does not look like a lost connection.
    val loading = model.modelWaking
    if (loading || model.warming) {
        val now = ticking(loading)
        val waited = now - model.wakeStartedAt
        if (!loading || waited > 2500) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 4.dp)) {
                CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
                Text(
                    "  " + if (loading) tr("The model is loading on the PC: %s", span(waited)) else tr("Preparing the new chat"),
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
    if (quiet || timed) {
        val now = ticking(timed)
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 4.dp)) {
            if (quiet) CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
            Text(
                (if (quiet) "  " else "") + if (timed) tr(if (quiet) "Hermes is working for %s" else "Working for %s", span(now - model.turnStarted)) else tr(if (quiet) "Hermes is working" else "Working"),
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    } else {
        Spacer(Modifier.height(1.dp))
    }
}

@Composable
private fun ItemView(item: Item, model: AppModel, edit: Boolean, again: Boolean, onZoom: (File) -> Unit, onFind: () -> Unit) {
    when (item) {
        is UserItem -> {
            if (!item.imagesFetched) LaunchedEffect(item.key) { model.fetchSent(item) }
            UserBubble(item, model.showTimes, onZoom, onFind, if (edit) ({ changed -> model.redo(changed) }) else null)
        }
        is AssistantItem -> AssistantBlock(item, model, again, onZoom, onFind)
        is ToolItem -> ToolRow(item, model.showTimes)
        is ApprovalItem -> ApprovalCard(item, model)
        is QuestionItem -> QuestionCard(item, model)
        is NoticeItem -> if (item.quiet) {
            Text(item.text, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        } else {
            Text(item.text, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
        }
    }
}

@Composable
private fun Picture(file: File, modifier: Modifier, onClick: (() -> Unit)? = null) {
    val bitmap = rememberPicture(file)
    val shaped = modifier.clip(RoundedCornerShape(12.dp))
    if (bitmap == null) {
        Box(shaped.height(120.dp).background(MaterialTheme.colorScheme.surfaceContainerHigh))
    } else {
        Image(
            bitmap, null, contentScale = ContentScale.FillWidth,
            modifier = if (onClick != null) shaped.clickable(onClick = onClick) else shaped,
        )
    }
}

@Composable
private fun UserBubble(item: UserItem, showTimes: Boolean, onZoom: (File) -> Unit, onFind: () -> Unit, onChange: ((String) -> Unit)? = null) {
    var changing by remember(item.key) { mutableStateOf(false) }
    if (changing && onChange != null) {
        var words by remember { mutableStateOf(androidx.compose.ui.text.input.TextFieldValue(item.text, androidx.compose.ui.text.TextRange(item.text.length))) }
        AlertDialog(
            onDismissRequest = { changing = false },
            title = { Text(tr("Change the message")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(value = words, onValueChange = { words = it }, maxLines = 8, modifier = Modifier.fillMaxWidth())
                    Text(
                        tr("The answer to it is taken out of the chat, and the changed message is asked anew."),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
            confirmButton = {
                TextButton(enabled = words.text.isNotBlank(), onClick = {
                    changing = false
                    onChange(words.text)
                }) { Text(tr("Ask again")) }
            },
            dismissButton = { TextButton(onClick = { changing = false }) { Text(tr("Cancel")) } },
        )
    }
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
        Column(Modifier.widthIn(max = 320.dp), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (!item.imagesFetched) Text(tr("%s (being fetched)", tr("Photo")), style = MaterialTheme.typography.labelMedium)
            for (f in item.images) Picture(f, Modifier.width(220.dp)) { onZoom(f) }
            for (f in item.files) FileChip(f.name, f.size)
            if (item.text.isNotEmpty()) {
                Surface(color = MaterialTheme.colorScheme.primaryContainer, shape = RoundedCornerShape(18.dp, 18.dp, 4.dp, 18.dp)) {
                    SelectionContainer {
                        Text(
                            item.text,
                            color = MaterialTheme.colorScheme.onPrimaryContainer,
                            style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.padding(horizontal = 14.dp, vertical = 9.dp),
                        )
                    }
                }
            }
            val sent = if (showTimes && item.at > 0) clock(item.at) else ""
            if (item.voice || sent.isNotEmpty() || onChange != null || item.text.isNotBlank()) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    if (item.voice || sent.isNotEmpty()) TimeNote(listOf(if (item.voice) tr("spoken") else "", sent).filter { it.isNotEmpty() }.joinToString("  ·  "))
                    if (onChange != null) SmallAction(rememberVectorPainter(Icons.Filled.Edit), tr("Change this message and ask again")) { changing = true }
                    if (item.text.isNotBlank()) MessageActions(item.text, onFind)
                }
            }
        }
    }
}

/** A file that goes or went with a message: its name, its size when known, and a cross to take it out again. */
@Composable
private fun FileChip(name: String, size: Long, onRemove: (() -> Unit)? = null) {
    Surface(color = MaterialTheme.colorScheme.surfaceContainerHigh, shape = RoundedCornerShape(12.dp)) {
        Row(
            Modifier.widthIn(max = 260.dp).padding(start = 10.dp, end = if (onRemove == null) 12.dp else 4.dp, top = 7.dp, bottom = 7.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(painterResource(R.drawable.ic_file), null, Modifier.size(22.dp), tint = MaterialTheme.colorScheme.primary)
            Column(Modifier.weight(1f, fill = false)) {
                Text(name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface)
                if (size > 0) {
                    Text(
                        if (size < 1024 * 1024) "%.0f KB".format(maxOf(1.0, size / 1024.0)) else "%.1f MB".format(size / 1048576.0),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            if (onRemove != null) {
                Box(Modifier.size(28.dp).clip(CircleShape).clickable(onClick = onRemove), contentAlignment = Alignment.Center) {
                    Icon(Icons.Filled.Close, tr("Remove this file"), Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}

/**
 * A page Hermes made, such as a chart, shown inside the chat. It is drawn by the phone's own web
 * view from the file fetched from the PC. The page may run its own script, because that is how a
 * chart draws itself, but it cannot read files on the phone and cannot lead anywhere else.
 */
@Composable
private fun Page(file: File) {
    var full by remember { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        // As tall as the page itself turns out to be, within reason: a chart is not a whole screen.
        var tall by remember(file) { mutableStateOf(300) }
        Surface(shape = RoundedCornerShape(12.dp), color = MaterialTheme.colorScheme.surfaceContainerHigh) {
            PageView(file, Modifier.fillMaxWidth().height(tall.dp)) { tall = it.coerceIn(140, 640) }
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(tr("Page from Hermes"), style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            TextButton(onClick = { full = true }) { Text(tr("Open full screen")) }
            val save = LocalSaver.current
            TextButton(onClick = { save(file) }) { Text(tr("Save")) }
        }
    }
    if (full) {
        androidx.compose.ui.window.Dialog(
            onDismissRequest = { full = false },
            properties = androidx.compose.ui.window.DialogProperties(usePlatformDefaultWidth = false),
        ) {
            Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.surface) {
                Column {
                    TextButton(onClick = { full = false }) { Text(tr("Close")) }
                    PageView(file, Modifier.fillMaxSize())
                }
            }
        }
    }
}

@android.annotation.SuppressLint("SetJavaScriptEnabled")
@Composable
private fun PageView(file: File, modifier: Modifier, onHeight: (Int) -> Unit = {}) {
    val text = remember(file) { runCatching { file.readText() }.getOrDefault("") }
    androidx.compose.ui.viewinterop.AndroidView(
        modifier = modifier,
        factory = { context ->
            android.webkit.WebView(context).apply {
                settings.javaScriptEnabled = true // a chart draws itself with a script
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.builtInZoomControls = true
                settings.displayZoomControls = false
                // Laid out for the width of the phone, not shrunk from the width of a desktop
                // screen: the letters of a chart stay readable.
                settings.useWideViewPort = false
                webViewClient = object : android.webkit.WebViewClient() {
                    // The page stays what Hermes made: a tap on a link in it does not load another page here.
                    override fun shouldOverrideUrlLoading(view: android.webkit.WebView?, request: android.webkit.WebResourceRequest?) = true

                    override fun onPageFinished(view: android.webkit.WebView?, url: String?) {
                        // How far down the page's own content reaches. Not the height of the page:
                        // many pages stretch themselves to fill whatever window they are given.
                        val reach = "(function(){var b=document.body,m=0;if(!b)return 0;for(var i=0;i<b.children.length;i++){" +
                            "var r=b.children[i].getBoundingClientRect();if(r.height>0&&r.bottom>m)m=r.bottom;}return Math.ceil(m+window.scrollY);})()"
                        view?.evaluateJavascript(reach) { v ->
                            v?.trim('"')?.toDoubleOrNull()?.takeIf { it > 0 }?.let { onHeight(it.toInt() + 16) }
                        }
                    }
                }
                loadDataWithBaseURL(
                    "https://page.invalid/", text,
                    if (file.name.endsWith(".svg", ignoreCase = true)) "image/svg+xml" else "text/html", "utf-8", null,
                )
            }
        },
    )
}

@Composable
private fun AssistantBlock(item: AssistantItem, model: AppModel, again: Boolean, onZoom: (File) -> Unit, onFind: () -> Unit) {
    val shown = remember(item.text) { withoutMediaLines(item.text) }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (item.thinking.isNotBlank()) Thinking(item, shown.isBlank())
        if (shown.isNotBlank()) {
            SelectionContainer { RichText(shown, MaterialTheme.colorScheme.onSurface) }
        }
        for (f in item.pictures) Picture(f, Modifier.fillMaxWidth()) { onZoom(f) }
        for (f in item.videos) VideoCard(f)
        for (f in item.pages) Page(f)
        val save = LocalSaver.current
        val context = LocalContext.current
        for (clip in item.audio) Row(verticalAlignment = Alignment.CenterVertically) {
            val playing = model.clipPlaying(clip)
            Surface(
                color = MaterialTheme.colorScheme.secondaryContainer,
                shape = RoundedCornerShape(20.dp),
                modifier = Modifier.clickable { model.playClip(clip) },
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(horizontal = 14.dp, vertical = 8.dp)) {
                    Icon(
                        painterResource(if (playing) R.drawable.ic_stop else R.drawable.ic_volume),
                        null,
                        Modifier.size(20.dp),
                        tint = MaterialTheme.colorScheme.onSecondaryContainer,
                    )
                    Text(
                        if (playing) "  " + tr("Stop") else "  " + tr("Play audio from Hermes"),
                        style = MaterialTheme.typography.labelLarge,
                        color = MaterialTheme.colorScheme.onSecondaryContainer,
                    )
                }
            }
            TextButton(onClick = { save(clip) }) { Text(tr("Save")) }
        }
        // A file the chat cannot show stays on the PC. Saving fetches it first.
        for (remote in item.downloads) Row(verticalAlignment = Alignment.CenterVertically) {
            Surface(color = MaterialTheme.colorScheme.surfaceContainerHigh, shape = RoundedCornerShape(8.dp), modifier = Modifier.weight(1f, fill = false)) {
                Text(tr("File on the PC: %s", remote.name), style = MaterialTheme.typography.labelMedium, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp))
            }
            TextButton(onClick = {
                android.widget.Toast.makeText(context, tr("Fetching the file from the PC"), android.widget.Toast.LENGTH_SHORT).show()
                model.fetchForSaving(remote) { got ->
                    if (got != null) save(got)
                    else android.widget.Toast.makeText(context, tr("%s (could not be fetched)", remote.name), android.widget.Toast.LENGTH_LONG).show()
                }
            }) { Text(tr("Save")) }
        }
        for (name in item.files) {
            Surface(color = MaterialTheme.colorScheme.surfaceContainerHigh, shape = RoundedCornerShape(8.dp)) {
                Text(tr("File on the PC: %s", name), style = MaterialTheme.typography.labelMedium, modifier = Modifier.padding(horizontal = 10.dp, vertical = 6.dp))
            }
        }
        if (!item.streaming && shown.isNotBlank()) {
            val speaking = model.speakingKey == item.key
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                SmallAction(
                    painterResource(if (speaking) R.drawable.ic_stop else R.drawable.ic_volume),
                    if (speaking) tr("Stop reading") else tr("Read aloud"),
                ) { model.speak(item) }
                SmallAction(painterResource(R.drawable.ic_copy), tr("Copy the answer")) { copyOut(context, shown) }
                MessageActions(shown, onFind)
                if (again) SmallAction(rememberVectorPainter(Icons.Filled.Refresh), tr("Answer again")) { model.redo() }
                if (model.showTimes && item.at > 0) {
                    TimeNote(
                        "  " + clock(item.at) + (item.took?.let { "  ·  " + tr("after %s", span(it)) } ?: "") +
                            (item.rate?.let { "  ·  " + tr("%s tok/s", speed(it)) } ?: ""),
                    )
                }
            }
        }
    }
}

@Composable
private fun Thinking(item: AssistantItem, answerPending: Boolean) {
    var open by remember(item.key) { mutableStateOf(false) }
    val live = item.streaming && answerPending
    Surface(
        color = MaterialTheme.colorScheme.surfaceContainer,
        shape = RoundedCornerShape(10.dp),
        modifier = Modifier.fillMaxWidth().clickable { open = !open },
    ) {
        Column(Modifier.padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(
                if (live) tr("Thinking") else if (open) tr("Thoughts (tap to hide)") else tr("Thoughts (tap to show)"),
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (open) {
                Text(item.thinking.trim(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else if (live) {
                Text(
                    item.thinking.takeLast(160).replace('\n', ' ').trim(),
                    maxLines = 2,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}

private fun toolLabel(name: String): String = when (name) {
    "terminal" -> tr("Running a command")
    "execute_code" -> tr("Running code")
    "read_file" -> tr("Reading a file")
    "patch", "write_file" -> tr("Editing a file")
    "web_search" -> tr("Searching the web")
    "web_extract" -> tr("Reading a web page")
    "vision_analyze" -> tr("Looking at a picture")
    "browser_exec" -> tr("Using the browser")
    "delegate_task" -> tr("Handing work to a helper")
    "memory" -> tr("Using memory")
    "image_generate" -> tr("Making a picture")
    else -> name.replace('_', ' ').replaceFirstChar { it.uppercase() }
}

@Composable
private fun ToolRow(item: ToolItem, showTimes: Boolean) {
    val running = showTimes && !item.done && item.at > 0
    val now = ticking(running)
    val time = when {
        !showTimes -> ""
        item.took != null -> "  ·  ${span(item.took)}"
        running -> "  ·  ${span(now - item.at)}"
        else -> ""
    }
    // A step opens to show what it was given and what came back, as other chats with a model do.
    val more = item.input.isNotEmpty() || item.output.isNotEmpty()
    var open by rememberSaveable(item.key) { mutableStateOf(false) }
    Column {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            modifier = if (!more) Modifier else Modifier.clip(RoundedCornerShape(6.dp))
                .clickable(onClickLabel = if (open) tr("Hide the details") else tr("Show the details")) { open = !open }
                .padding(vertical = 2.dp),
        ) {
            if (item.done) {
                Icon(Icons.Filled.Check, null, Modifier.size(16.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                CircularProgressIndicator(Modifier.size(14.dp), strokeWidth = 2.dp)
            }
            Text("  ${toolLabel(item.name)}$time", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (more) {
                Icon(
                    if (open) Icons.Filled.KeyboardArrowUp else Icons.Filled.KeyboardArrowDown,
                    if (open) tr("Hide the details") else tr("Show the details"),
                    Modifier.padding(start = 4.dp).size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        if (open && more) {
            Column(Modifier.padding(start = 22.dp, top = 4.dp, bottom = 4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                if (item.input.isNotEmpty()) StepText(tr("Input"), item.input)
                if (item.output.isNotEmpty()) StepText(tr("Result"), item.output)
            }
        }
    }
}

/** One part of an opened step: text that can be selected, and copied whole with the button in its corner. */
@Composable
private fun StepText(title: String, text: String) {
    val long = remember(text) { text.length > 700 || text.count { it == '\n' } > 12 }
    var all by rememberSaveable(title, text.length) { mutableStateOf(false) }
    Text(title, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    Box(Modifier.fillMaxWidth()) {
        Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest, shape = RoundedCornerShape(8.dp), modifier = Modifier.fillMaxWidth()) {
            SelectionContainer {
                Text(
                    text,
                    fontFamily = FontFamily.Monospace,
                    style = MaterialTheme.typography.bodySmall,
                    maxLines = if (all || !long) Int.MAX_VALUE else 12,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.padding(start = 10.dp, top = 8.dp, end = 34.dp, bottom = 8.dp),
                )
            }
        }
        CopyCorner(text, Modifier.align(Alignment.TopEnd))
    }
    if (long) TextButton(onClick = { all = !all }) { Text(if (all) tr("Show less") else tr("Show all")) }
}

@Composable
private fun ApprovalCard(item: ApprovalItem, model: AppModel) {
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.secondaryContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(item.title, style = MaterialTheme.typography.titleSmall)
            if (item.detail.isNotBlank()) {
                Text(item.detail, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall, maxLines = 14, overflow = TextOverflow.Ellipsis)
            }
            when (item.answer) {
                null -> {
                    if ("once" in item.choices) {
                        Button(onClick = { model.answerApproval(item, "once") }, modifier = Modifier.fillMaxWidth()) { Text(tr("Allow once")) }
                    }
                    if ("session" in item.choices) {
                        OutlinedButton(onClick = { model.answerApproval(item, "session") }, modifier = Modifier.fillMaxWidth()) { Text(tr("Allow for this chat")) }
                    }
                    TextButton(onClick = { model.answerApproval(item, "deny") }, modifier = Modifier.fillMaxWidth()) { Text(tr("Deny")) }
                }
                "deny" -> Text(tr("Denied"), style = MaterialTheme.typography.labelLarge)
                else -> Text(tr("Allowed"), style = MaterialTheme.typography.labelLarge)
            }
        }
    }
}

@Composable
private fun QuestionCard(item: QuestionItem, model: AppModel) {
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.tertiaryContainer), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(tr("Hermes asks"), style = MaterialTheme.typography.titleSmall)
            Text(item.question, style = MaterialTheme.typography.bodyLarge)
            if (!item.answered && item.key == model.pendingQuestion?.key) {
                item.choices.forEachIndexed { index, choice ->
                    val label = "${index + 1}. $choice"
                    if (item.multi) {
                        val checked = index in item.selected
                        Row(
                            modifier = Modifier.fillMaxWidth().toggleable(
                                value = checked, enabled = !item.sending, role = Role.Checkbox,
                                onValueChange = { model.pickChoice(item, index) },
                            ).padding(vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Checkbox(checked, onCheckedChange = null, enabled = !item.sending)
                            Text(label, modifier = Modifier.weight(1f))
                        }
                    } else {
                        OutlinedButton(onClick = { model.pickChoice(item, index) }, enabled = !item.sending,
                            modifier = Modifier.fillMaxWidth()) { Text(label) }
                    }
                }
                if (item.multi) {
                    Button(onClick = { model.confirmChoices(item) }, modifier = Modifier.fillMaxWidth(),
                        enabled = !item.sending && item.selected.isNotEmpty()) { Text(tr("Confirm")) }
                }
                Text(when {
                    item.sending -> tr("Sending answer…")
                    item.choices.isEmpty() -> tr("Type your answer below.")
                    model.talkOn && item.multi -> tr("Say your choices, then say confirm.")
                    model.talkOn -> tr("Say the option number or name, or say repeat.")
                    else -> tr("Or type another answer below.")
                }, style = MaterialTheme.typography.labelMedium)
            }
        }
    }
}

/** Shown during a hands-free conversation: what the app is doing, and the words it has understood so far. */
@Composable
private fun TalkPanel(model: AppModel) {
    val scheme = MaterialTheme.colorScheme
    val view = androidx.compose.ui.platform.LocalView.current
    androidx.compose.runtime.DisposableEffect(Unit) {
        view.keepScreenOn = true // a conversation should not end because the screen timed out
        onDispose { view.keepScreenOn = false }
    }
    val loadingFor = if (model.modelWaking) ticking(true) - model.wakeStartedAt else 0L
    val (label, colour) = if (loadingFor > 2500 && (model.talkPhase == AppModel.Talk.Thinking || model.talkPhase == AppModel.Talk.Listening)) {
        tr("The model is loading on the PC: %s", span(loadingFor)) to scheme.outline
    } else when (model.talkPhase) {
        AppModel.Talk.Listening -> (if (model.fishTalk) "Realtime1-Mini · " + tr("Listening. Just talk.") else tr("Listening. Just talk.")) to scheme.primary
        AppModel.Talk.Choosing -> (if (model.pendingQuestion?.choices.isNullOrEmpty()) tr("Waiting for your answer") else tr("Waiting for your choice")) to scheme.primary
        AppModel.Talk.Hearing -> tr("Hearing you") to scheme.primary
        AppModel.Talk.Thinking -> tr("Hermes is thinking. Tap here to cancel.") to scheme.outline
        AppModel.Talk.Speaking -> (if (model.talkByVoice) tr("Hermes is speaking. Talk or tap here to interrupt.") else tr("Hermes is speaking. Tap here to interrupt.")) to Color(0xFF2E9E5B)
    }
    val live = model.talkPhase == AppModel.Talk.Listening || model.talkPhase == AppModel.Talk.Hearing || model.talkPhase == AppModel.Talk.Choosing
    val dot by androidx.compose.animation.core.animateDpAsState(if (live) 10.dp + 18.dp * model.talkLevel.coerceIn(0f, 1f) else 12.dp, label = "level")
    Surface(
        shape = RoundedCornerShape(18.dp),
        color = scheme.surfaceContainerHighest.copy(alpha = 0.94f),
        shadowElevation = 3.dp,
        modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(18.dp)).clickable { model.tapInterrupt() },
    ) {
        Row(Modifier.padding(horizontal = 12.dp, vertical = 9.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(30.dp), contentAlignment = Alignment.Center) {
                Box(Modifier.size(dot).clip(CircleShape).background(colour))
            }
            Column(Modifier.weight(1f).padding(start = 8.dp)) {
                Text(label, style = MaterialTheme.typography.labelLarge, color = scheme.onSurface)
                if (model.talkHeard.isNotBlank()) {
                    Text(
                        model.talkHeard,
                        style = MaterialTheme.typography.bodyMedium,
                        color = scheme.onSurfaceVariant,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun InputBar(model: AppModel, online: Boolean, onSent: () -> Unit) {
    val context = LocalContext.current
    val scheme = MaterialTheme.colorScheme
    var field by rememberSaveable(stateSaver = androidx.compose.ui.text.input.TextFieldValue.Saver) {
        mutableStateOf(androidx.compose.ui.text.input.TextFieldValue(""))
    }
    val text = field.text

    /** Puts words into the field, with the cursor after them. */
    fun put(words: String) {
        field = androidx.compose.ui.text.input.TextFieldValue(words, androidx.compose.ui.text.TextRange(words.length))
    }
    // Words handed over from elsewhere: a beginning that was tapped, or text another app shared.
    // A beginning that waits to be completed also puts the cursor into the field and opens the keyboard.
    val fieldFocus = remember { androidx.compose.ui.focus.FocusRequester() }
    val keyboard = androidx.compose.ui.platform.LocalSoftwareKeyboardController.current
    LaunchedEffect(model.draft) {
        model.draft?.let {
            // A beginning goes in front of what is in the field already, such as a link another app
            // shared, unless that is only another beginning.
            val kept = text.trim()
            val beginning = it.endsWith(" ") && kept.isNotEmpty() && (STARTERS + STARTER_WEB).none { s -> tr(s) == kept }
            put(if (beginning) it + kept else it)
            model.draft = null
            if (it.endsWith(" ")) {
                runCatching { fieldFocus.requestFocus() }
                keyboard?.show()
            }
        }
    }
    // The buttons sit level with the last line of the field, whatever the sizes of the text and of the buttons.
    val scale = ThemeState.controlScale
    val fieldPad = 8.dp * scale
    val lift = with(LocalDensity.current) {
        ((MaterialTheme.typography.bodyLarge.lineHeight.toDp() + fieldPad * 2 - BUTTON * scale) / 2).coerceAtLeast(0.dp)
    }
    var menu by remember { mutableStateOf(false) }
    var levels by remember { mutableStateOf(false) }
    var cameraFile by remember { mutableStateOf<File?>(null) }

    val pickPhoto = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) model.addPicture(uri)
    }
    val pickFiles = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        uris.forEach { model.addFile(it) }
    }
    val takePhoto = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { taken ->
        val f = cameraFile
        if (taken && f != null) model.addPicture(f)
    }

    fun openCamera() {
        val f = model.newCameraFile()
        cameraFile = f
        takePhoto.launch(FileProvider.getUriForFile(context, context.packageName + ".files", f))
    }

    val cameraPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) openCamera() else model.message = tr("The camera permission is needed to take a photo.")
    }
    val micPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        when {
            !granted -> model.message = tr("The microphone permission is needed for voice.")
            model.handsFree -> model.startTalk()
            else -> model.startRecording()
        }
    }

    fun granted(permission: String) = ContextCompat.checkSelfPermission(context, permission) == PackageManager.PERMISSION_GRANTED
    val notifyPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { }

    val question = model.pendingQuestion != null

    Column(Modifier.padding(start = 10.dp, end = 10.dp, bottom = 8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (model.pendingImages.isNotEmpty()) {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (f in model.pendingImages.toList()) {
                    Box {
                        Picture(f, Modifier.width(84.dp))
                        Box(
                            Modifier.align(Alignment.TopEnd).padding(3.dp).size(22.dp).clip(CircleShape).background(Color(0x99000000))
                                .clickable { model.pendingImages.remove(f) },
                            contentAlignment = Alignment.Center,
                        ) { Icon(Icons.Filled.Close, tr("Remove this picture"), Modifier.size(14.dp), tint = Color.White) }
                    }
                }
            }
        }
        if (model.pendingFiles.isNotEmpty()) {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (f in model.pendingFiles.toList()) FileChip(f.name, f.size) { model.removePendingFile(f) }
            }
        }
        if (model.recording || model.transcribing) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(horizontal = 6.dp)) {
                Box(Modifier.size(10.dp).clip(CircleShape).background(if (model.recording) Color(0xFFD03030) else scheme.outline))
                Text(
                    if (model.recording) "  " + tr("Recording. Tap the square to send.") else "  " + tr("Turning your words into text"),
                    color = scheme.onBackground,
                    style = MaterialTheme.typography.labelLarge,
                    modifier = Modifier.weight(1f),
                )
                if (model.recording) TextButton(onClick = { model.stopRecording(send = false) }) { Text(tr("Cancel")) }
            }
        }
        if (model.talkOn) TalkPanel(model)
        // Messages the user might send next. A tap puts one into the field, where it can still be changed.
        if (model.suggestions.isNotEmpty() && text.isEmpty() && !model.busy && !model.recording && !model.transcribing && !model.talkOn && !question) {
            Row(
                Modifier.horizontalScroll(rememberScrollState()).padding(vertical = 2.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                for (suggestion in model.suggestions) {
                    Surface(
                        onClick = { put(suggestion) },
                        shape = RoundedCornerShape(16.dp),
                        color = scheme.surfaceContainerHighest.copy(alpha = 0.94f),
                        shadowElevation = 2.dp,
                        border = BorderStroke(1.dp, scheme.outlineVariant),
                    ) {
                        Text(
                            suggestion,
                            maxLines = 1,
                            style = MaterialTheme.typography.bodyMedium,
                            color = scheme.onSurface,
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                        )
                    }
                }
            }
        }
        // The buttons sit on the last line of the field, so they stay in place while the text grows upward.
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
            Box(Modifier.padding(bottom = lift)) {
                FloatButton(rememberVectorPainter(Icons.Filled.Add), tr("Add a picture or a file"), enabled = !model.recording) { menu = true }
                DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    DropdownMenuItem(
                        text = { Text(tr("Photo library")) },
                        leadingIcon = { Icon(painterResource(R.drawable.ic_image), null) },
                        onClick = {
                            menu = false
                            pickPhoto.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(tr("Take a photo")) },
                        leadingIcon = { Icon(painterResource(R.drawable.ic_camera), null) },
                        onClick = {
                            menu = false
                            if (granted(Manifest.permission.CAMERA)) openCamera() else cameraPermission.launch(Manifest.permission.CAMERA)
                        },
                    )
                    DropdownMenuItem(
                        text = { Text(tr("File")) },
                        leadingIcon = { Icon(painterResource(R.drawable.ic_file), null) },
                        onClick = {
                            menu = false
                            pickFiles.launch(arrayOf("*/*"))
                        },
                    )
                }
            }

            Surface(
                shape = RoundedCornerShape(20.dp),
                color = scheme.surfaceContainerHighest.copy(alpha = 0.94f),
                shadowElevation = 3.dp,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.weight(1f),
            ) {
                BasicTextField(
                    value = field,
                    onValueChange = { field = it },
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = scheme.onSurface),
                    cursorBrush = SolidColor(scheme.primary),
                    maxLines = 5,
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = fieldPad)
                        .focusRequester(fieldFocus),
                    decorationBox = { inner ->
                        Box {
                            if (text.isEmpty()) {
                                Text(
                                    if (question) tr("Your answer") else if (online) tr(if (model.chatKind == ChatKind.Raw) "Message the model" else "Message Hermes") else tr("Waiting for the PC"),
                                    style = MaterialTheme.typography.bodyLarge,
                                    color = scheme.onSurfaceVariant,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            inner()
                        }
                    },
                )
            }

            Box(Modifier.padding(bottom = lift)) {
                val name = tr(AppModel.LEVELS.firstOrNull { it.first == model.thinking }?.second ?: tr("Hermes setting"))
                FloatButton(
                    painterResource(if (model.thinking in setOf("low", "medium", "high")) R.drawable.ic_bulb else R.drawable.ic_bulb_outline),
                    tr("Thinking: %s", name),
                    tint = when (model.thinking) {
                        "none" -> scheme.onSurface.copy(alpha = 0.35f)
                        "" -> null
                        else -> scheme.primary
                    },
                ) { levels = true }
                DropdownMenu(expanded = levels, onDismissRequest = { levels = false }) {
                    Text(
                        tr("How hard Hermes thinks"),
                        style = MaterialTheme.typography.labelMedium,
                        color = scheme.onSurfaceVariant,
                        modifier = Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
                    )
                    for ((level, label) in AppModel.LEVELS) {
                        DropdownMenuItem(
                            text = { Text(if (level == "none") tr("Off, fastest answers") else tr(label)) },
                            leadingIcon = {
                                if (level == model.thinking) Icon(Icons.Filled.Check, tr("Chosen")) else Spacer(Modifier.size(24.dp))
                            },
                            onClick = {
                                levels = false
                                model.changeThinking(level)
                            },
                        )
                    }
                }
            }

            val hasContent = text.isNotBlank() || model.pendingImages.isNotEmpty() || model.pendingFiles.isNotEmpty()
            Box(Modifier.padding(bottom = lift)) {
                when {
                    model.recording -> FloatButton(painterResource(R.drawable.ic_stop), tr("Send the recording"), filled = true) {
                        model.stopRecording(send = true)
                    }
                    model.talkOn && !hasContent -> FloatButton(painterResource(R.drawable.ic_stop), tr("End the conversation"), filled = true) {
                        model.endTalk()
                    }
                    model.busy && !question -> FloatButton(painterResource(R.drawable.ic_stop), tr("Stop the answer")) { model.stop() }
                    hasContent -> FloatButton(rememberVectorPainter(Icons.AutoMirrored.Filled.Send), tr("Send"), filled = true, enabled = online && model.pendingQuestion?.sending != true) {
                        if (android.os.Build.VERSION.SDK_INT >= 33 && model.shouldAskForNotifications()) {
                            notifyPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
                        }
                        if (model.maySend()) {
                            model.send(text)
                            put("")
                            onSent()
                        }
                    }
                    else -> FloatButton(
                        painterResource(R.drawable.ic_mic),
                        if (model.handsFree) tr("Start a conversation") else tr("Record a voice message"),
                        enabled = online && !model.transcribing,
                    ) {
                        when {
                            !granted(Manifest.permission.RECORD_AUDIO) -> micPermission.launch(Manifest.permission.RECORD_AUDIO)
                            model.handsFree -> model.startTalk()
                            else -> model.startRecording()
                        }
                    }
                }
            }
        }
    }
}
