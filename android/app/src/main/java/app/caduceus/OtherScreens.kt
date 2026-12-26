package app.caduceus

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.res.painterResource
import androidx.compose.foundation.layout.widthIn
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class, androidx.compose.foundation.ExperimentalFoundationApi::class)
@Composable
fun SessionsScreen(model: AppModel, onBack: () -> Unit, onOpen: (SessionRow) -> Unit) {
    var acting by remember { mutableStateOf<SessionRow?>(null) } // the chat whose menu is open
    var removing by remember { mutableStateOf<SessionRow?>(null) }
    var selected by androidx.compose.runtime.saveable.rememberSaveable(model.pcId) { mutableStateOf<String?>(null) }
    var expanded by remember(model.pcId, model.agents) { mutableStateOf(model.expandedGroups()) }
    var query by androidx.compose.runtime.saveable.rememberSaveable(model.pcId) { mutableStateOf("") }
    val context = androidx.compose.ui.platform.LocalContext.current
    val save = rememberSaver()

    // Looking for a chat. The list itself is searched at once; the chats kept on the phone are
    // read through, and Hermes is asked for older chats of that name, a moment after the last letter.
    val q = query.trim()
    var saidOnPhone by remember(model.pcId) { mutableStateOf<Set<String>>(emptySet()) }
    var older by remember(model.pcId) { mutableStateOf<List<SessionRow>>(emptyList()) }
    androidx.compose.runtime.LaunchedEffect(q, model.pcId, model.agents) {
        saidOnPhone = emptySet()
        older = emptyList()
        if (q.length < 2) return@LaunchedEffect
        saidOnPhone = model.rawChatsWith(q)
        kotlinx.coroutines.delay(400)
        older = model.chatsNamed(q)
    }
    val shown = if (q.isEmpty()) model.sessions else {
        val here = model.sessions.filter { model.chatMatches(it, q) || it.id in saidOnPhone }
        here + older.filter { o -> here.none { it.key == o.key } }
    }

    // No back handler here: the list of chats is the bottom of the app, and going back from it
    // leaves the app. The arrow at the top still returns to the chat that is open.
    val agents = model.agents + ChatAgent(PHONE_GROUP, tr("Model only"))
    val filter = selected?.takeIf { id -> agents.any { it.id == id } }
    val sections = agents.filter { filter == null || it.id == filter }
    val grouped = shown.groupBy { it.group }
    val unread = model.sessions.filter { it.unread }.groupingBy { it.group }.eachCount()

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(tr("Earlier chats")) },
                navigationIcon = { IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, tr("Back")) } },
                actions = { IconButton(onClick = { model.loadSessions() }) { Icon(Icons.Filled.Refresh, tr("Reload")) } },
            )
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
          // With several PCs paired, the list says whose chats it shows and lets another PC be chosen.
          if (model.pcs.size > 1) {
              Row(
                  Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
                  horizontalArrangement = Arrangement.spacedBy(8.dp),
              ) {
                  for (pc in model.pcs) {
                      androidx.compose.material3.FilterChip(
                          selected = pc.id == model.pcId,
                          enabled = !model.pcBusy,
                          onClick = { model.usePc(pc.id) },
                          label = { Text(pc.name.ifEmpty { tr("the PC") }, maxLines = 1) },
                      )
                  }
              }
          }
          androidx.compose.material3.OutlinedTextField(
              value = query,
              onValueChange = { query = it },
              singleLine = true,
              placeholder = { Text(tr("Search the chats")) },
              leadingIcon = { Icon(Icons.Filled.Search, null) },
              trailingIcon = {
                  if (query.isNotEmpty()) IconButton(onClick = { query = "" }) { Icon(Icons.Filled.Clear, tr("Clear the search")) }
              },
              shape = androidx.compose.foundation.shape.RoundedCornerShape(16.dp),
              modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
          )
          Row(
              Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
              horizontalArrangement = Arrangement.spacedBy(8.dp),
          ) {
              for (agent in listOf<ChatAgent?>(null) + agents) {
                  val count = if (agent == null) unread.values.sum() else unread[agent.id] ?: 0
                  androidx.compose.material3.FilterChip(
                      selected = filter == agent?.id,
                      onClick = { selected = agent?.id },
                      label = {
                          Text(agent?.label ?: tr("All"), Modifier.widthIn(max = 160.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                          if (count > 0) androidx.compose.material3.Badge(Modifier.padding(start = 6.dp)) {
                              Text(count.toString())
                          }
                      },
                  )
              }
          }
          Box(Modifier.fillMaxWidth().weight(1f)) {
            when {
                model.sessionsLoading && model.sessions.isEmpty() -> CircularProgressIndicator(Modifier.align(Alignment.Center))
                model.sessionsError != null -> Text(
                    tr("The list could not be loaded: %s", model.sessionsError),
                    color = MaterialTheme.colorScheme.error,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.align(Alignment.Center).padding(32.dp),
                )
                q.isNotEmpty() && sections.none { !grouped[it.id].isNullOrEmpty() } -> Text(
                    tr("No chat has these words in its name or in its first message."),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.align(Alignment.TopCenter).padding(32.dp),
                )
                else -> {
                  // A chat that became the newest goes in above the row that was first. Without this the
                  // list stays where it was, and the newest chat sits out of sight above its top edge.
                  val listState = androidx.compose.foundation.lazy.rememberLazyListState()
                  val newest = shown.firstOrNull()?.key
                  androidx.compose.runtime.LaunchedEffect(newest, filter, q, model.pcId) { listState.scrollToItem(0) }
                  LazyColumn(Modifier.fillMaxSize(), state = listState) {
                    for (agent in sections) {
                      val rows = grouped[agent.id].orEmpty()
                      if (q.isNotEmpty() && rows.isEmpty()) continue
                      val expandable = filter == null && q.isEmpty()
                      val folded = expandable && agent.id !in expanded
                      item(key = "group:" + agent.id) {
                          Row(
                              Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.surfaceContainer),
                              verticalAlignment = Alignment.CenterVertically,
                          ) {
                              Row(
                                  Modifier.weight(1f).clickable(enabled = expandable) {
                                      expanded = if (folded) expanded + agent.id else expanded - agent.id
                                      model.saveExpandedGroups(expanded)
                                  }.padding(horizontal = 14.dp, vertical = 13.dp),
                                  verticalAlignment = Alignment.CenterVertically,
                                  horizontalArrangement = Arrangement.spacedBy(8.dp),
                              ) {
                                  if (expandable) Icon(
                                      Icons.AutoMirrored.Filled.KeyboardArrowRight,
                                      if (folded) tr("Expand") else tr("Collapse"),
                                      Modifier.size(20.dp).rotate(if (folded) 0f else 90f),
                                  )
                                  Text(agent.label, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.titleSmall,
                                      maxLines = 1, overflow = TextOverflow.Ellipsis)
                                  Text(rows.size.toString(), style = MaterialTheme.typography.labelMedium,
                                      color = MaterialTheme.colorScheme.onSurfaceVariant)
                              }
                              IconButton(
                                  onClick = {
                                      model.newChat(agentKind(agent.id), profile = agent.id)
                                      onBack()
                                  },
                                  enabled = agent.id !in model.unavailableAgents && !model.pcBusy,
                              ) {
                                  Icon(painterResource(R.drawable.ic_chat_add), tr("New chat with %s", agent.label),
                                      modifier = Modifier.size(22.dp), tint = MaterialTheme.colorScheme.primary)
                              }
                          }
                      }
                      if (folded) continue
                      if (rows.isEmpty()) item {
                          Text(
                              if (agent.id in model.unavailableAgents) tr("Agent unavailable") else tr("No chats yet"),
                              style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                              modifier = Modifier.padding(horizontal = 22.dp, vertical = 14.dp),
                          )
                      }
                      items(rows, key = { "chat:" + it.key }) { row ->
                          Column(
                              Modifier.fillMaxWidth()
                                  .combinedClickable(onClick = { onOpen(row) }, onLongClick = { acting = row })
                                  .padding(horizontal = 16.dp, vertical = 12.dp),
                          ) {
                              Row(verticalAlignment = Alignment.CenterVertically) {
                                  if (row.unread) androidx.compose.material3.Badge(Modifier.padding(end = 8.dp))
                                  if (row.key in model.pinned) {
                                      Icon(
                                          androidx.compose.ui.res.painterResource(R.drawable.ic_pin), tr("Pinned"),
                                          Modifier.padding(end = 6.dp).size(16.dp), tint = MaterialTheme.colorScheme.primary,
                                      )
                                  }
                                  Text(
                                      row.title.ifEmpty { row.preview.ifEmpty { tr("Untitled chat") } },
                                      maxLines = 1,
                                      overflow = TextOverflow.Ellipsis,
                                      style = MaterialTheme.typography.titleMedium,
                                  )
                              }
                              if (row.title.isNotEmpty() && row.preview.isNotEmpty()) {
                                  Text(
                                      row.preview,
                                      maxLines = 1,
                                      overflow = TextOverflow.Ellipsis,
                                      style = MaterialTheme.typography.bodyMedium,
                                      color = MaterialTheme.colorScheme.onSurfaceVariant,
                                  )
                              }
                              val ago = if (row.lastActive > 0) ago((row.lastActive * 1000).toLong()) else ""
                              Text(
                                  listOf(
                                      ago, tr("%d messages", row.messages),
                                      when (row.kind) {
                                          ChatKind.Raw -> tr("Model only")
                                          ChatKind.Clean -> tr("Clean Hermes chat")
                                          else -> ""
                                      },
                                      if (row.running) tr("working now") else "",
                                  ).filter { it.isNotEmpty() }.joinToString("  ·  "),
                                  style = MaterialTheme.typography.labelSmall,
                                  color = MaterialTheme.colorScheme.onSurfaceVariant,
                              )
                          }
                          HorizontalDivider()
                      }
                    }
                    item {
                        Text(
                            tr("Press and hold a chat to pin it, save it as a file or remove it."),
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.fillMaxWidth().padding(16.dp),
                            textAlign = TextAlign.Center,
                        )
                    }
                  }
                }
            }
          }
        }
    }
    acting?.let { row ->
        // What can be done with a chat. The file is the chat as text, with the marks of Markdown.
        val asFile = { then: (java.io.File) -> Unit ->
            acting = null
            model.exportChat(row) { file ->
                if (file != null) then(file)
                else android.widget.Toast.makeText(context, tr("The chat could not be read."), android.widget.Toast.LENGTH_LONG).show()
            }
        }
        AlertDialog(
            onDismissRequest = { acting = null },
            title = {
                Text(
                    row.title.ifEmpty { row.preview.ifEmpty { tr("Untitled chat") } },
                    maxLines = 2, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleMedium,
                )
            },
            text = {
                Column {
                    for ((label, act) in listOf(
                        (if (row.key in model.pinned) tr("Unpin") else tr("Pin to the top")) to {
                            acting = null
                            model.togglePin(row.key)
                        },
                        tr("Save as a file") to { asFile { save(it) } },
                        tr("Share as a file") to { asFile { Keep.share(context, it) } },
                        tr("Remove") to {
                            acting = null
                            removing = row
                        },
                    )) {
                        Text(
                            label,
                            style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.fillMaxWidth().clip(androidx.compose.foundation.shape.RoundedCornerShape(10.dp))
                                .clickable(onClick = act).padding(horizontal = 4.dp, vertical = 12.dp),
                        )
                    }
                }
            },
            confirmButton = { TextButton(onClick = { acting = null }) { Text(tr("Cancel")) } },
        )
    }
    removing?.let { row ->
        val onPhone = row.kind == ChatKind.Raw
        AlertDialog(
            onDismissRequest = { removing = null },
            title = { Text(tr("Remove this chat?")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        row.title.ifEmpty { row.preview.ifEmpty { tr("Untitled chat") } },
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.titleMedium,
                    )
                    Text(tr(if (onPhone) "This chat is kept on this phone only. Deleting it cannot be undone." else "Hide takes the chat out of this list. It stays on the PC, and Hermes there can bring it back. Delete erases it on the PC for good."))
                }
            },
            confirmButton = {
                Row {
                    if (!onPhone) {
                        TextButton(onClick = {
                            removing = null
                            model.removeChat(row, forGood = false)
                        }) { Text(tr("Hide")) }
                    }
                    TextButton(onClick = {
                        removing = null
                        model.removeChat(row, forGood = true)
                    }) { Text(tr("Delete"), color = MaterialTheme.colorScheme.error) }
                }
            },
            dismissButton = { TextButton(onClick = { removing = null }) { Text(tr("Cancel")) } },
        )
    }
}

@Composable
private fun Fact(label: String, value: String, mono: Boolean = false) {
    Column {
        Text(label, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        SelectionContainer {
            Text(value.ifEmpty { "-" }, style = MaterialTheme.typography.bodyLarge, fontFamily = if (mono) FontFamily.Monospace else null)
        }
    }
}

/** Voices of Microsoft's Edge speech service that are offered by name. Any other can be typed in. */
/** The languages to choose from, all in view at once: each is named in its own language. */
@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun LanguageChoice() {
    val context = androidx.compose.ui.platform.LocalContext.current
    Text(tr("Language"), style = MaterialTheme.typography.bodyLarge)
    androidx.compose.foundation.layout.FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for ((code, name) in listOf("" to tr("Like the phone")) + Lang.available) {
            androidx.compose.material3.FilterChip(
                selected = Lang.choice == code,
                onClick = { Lang.choose(context, code) },
                label = { Text(name) },
            )
        }
    }
}

/** Which language is spoken in voice conversations. Hermes needs to know it to understand short phrases. */
@OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)
@Composable
private fun ConversationLanguage(model: AppModel) {
    Text(tr("Language of voice conversations"), style = MaterialTheme.typography.bodyLarge)
    androidx.compose.foundation.layout.FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for ((code, name) in listOf("" to tr("Detect automatically")) + Lang.available) {
            androidx.compose.material3.FilterChip(
                selected = model.speechLanguage == code,
                enabled = model.voiceProvider.isNotEmpty(),
                onClick = { model.changeSpeechLanguage(code) },
                label = { Text(name) },
            )
        }
    }
    Text(
        tr("Tells Hermes which language you speak and gives it a voice that speaks that language. With automatic detection, short words are often taken for English. This is a setting of Hermes on the PC."),
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

/** A voice offered by name. [who] and [speaks] are English words that are translated when shown. */
private class VoiceOption(val id: String, val name: String, val who: String, val speaks: String) {
    val label get() = "$name, ${tr(who)}, ${tr(speaks)}"
}

/**
 * Whether a voice speaks the language chosen for voice conversations. A voice speaks its own
 * language, and the "many languages" voices speak all of them. With no language chosen, every
 * voice is allowed.
 */
private fun voiceSpeaks(voice: String, language: String) =
    language.isEmpty() || voice.contains("Multilingual", ignoreCase = true) || voice.startsWith("$language-", ignoreCase = true)

private val VOICES = listOf(
    VoiceOption("en-US-AriaNeural", "Aria", "a woman", "American"),
    VoiceOption("en-US-JennyNeural", "Jenny", "a woman", "American"),
    VoiceOption("en-GB-SoniaNeural", "Sonia", "a woman", "British"),
    VoiceOption("en-US-GuyNeural", "Guy", "a man", "American"),
    VoiceOption("en-US-ChristopherNeural", "Christopher", "a man", "American"),
    VoiceOption("en-GB-RyanNeural", "Ryan", "a man", "British"),
    VoiceOption("en-US-AvaMultilingualNeural", "Ava", "a woman", "many languages"),
    VoiceOption("en-US-EmmaMultilingualNeural", "Emma", "a woman", "many languages"),
    VoiceOption("en-US-BrianMultilingualNeural", "Brian", "a man", "many languages"),
    VoiceOption("de-DE-KatjaNeural", "Katja", "a woman", "German"),
    VoiceOption("de-DE-ConradNeural", "Conrad", "a man", "German"),
    VoiceOption("es-ES-ElviraNeural", "Elvira", "a woman", "Spanish"),
    VoiceOption("es-ES-AlvaroNeural", "Alvaro", "a man", "Spanish"),
    VoiceOption("fr-FR-DeniseNeural", "Denise", "a woman", "French"),
    VoiceOption("fr-FR-HenriNeural", "Henri", "a man", "French"),
    VoiceOption("uk-UA-PolinaNeural", "Polina", "a woman", "Ukrainian"),
    VoiceOption("uk-UA-OstapNeural", "Ostap", "a man", "Ukrainian"),
    VoiceOption("zh-CN-XiaoxiaoNeural", "Xiaoxiao", "a woman", "Chinese"),
    VoiceOption("zh-CN-YunxiNeural", "Yunxi", "a man", "Chinese"),
)

@Composable
private fun PcVoice(model: AppModel) {
    androidx.compose.runtime.LaunchedEffect(model.pcId) { model.loadVoice() }
    val voice = model.pcVoice
    var editing by remember(model.pcId) { mutableStateOf("") }
    fun language(code: String) = java.util.Locale.forLanguageTag(code).getDisplayLanguage(Lang.locale).ifEmpty { code }
    fun label(id: String) = id.substringAfter("-").substringBefore("-").replace('_', ' ')
    fun selected(code: String) = model.speakers[code]?.takeIf { it in model.pcSpeakers[code].orEmpty() }.orEmpty()
    fun defaultName(code: String) = tr("PC default (%s)", label(model.pcDefaults[code].orEmpty()))
    Column(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
        Text(tr("Voice of the PC"), style = MaterialTheme.typography.bodyLarge)
        Text(
            when {
                voice == null -> tr("Shown when the phone is connected to the PC.")
                !voice.first || voice.second.isEmpty() -> tr("The PC has no voice of its own switched on, so this phone's own voice reads the answers. A voice is set up in Caduceus Link Desktop on the PC.")
                model.speakOnPhone -> tr("Turn off “Speak with the phone's own voice” to use PC voices.")
                model.pcSpeakers.isNotEmpty() -> tr("Choose a speaker for each language. Your choices apply only to this phone.")
                else -> tr(
                    "The PC reads these languages aloud itself: %s. Everything else is read by this phone's own voice.",
                    voice.second.joinToString(", ") { code -> java.util.Locale.forLanguageTag(code).getDisplayLanguage(Lang.locale).ifEmpty { code } },
                )
            },
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (voice?.first == true && model.speakOnPhone) {
            OutlinedButton(onClick = { model.changeSpeakOnPhone(false) }, enabled = !model.talkOn) {
                Text(tr("Use PC voices"))
            }
        }
        if (model.synthesisModes && model.pcSpeakers.isNotEmpty()) {
            Text(tr("Voice generation"), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 12.dp))
            Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                for ((mode, title) in listOf("fast" to "Fast", "balanced" to "Balanced", "quality" to "Quality")) {
                    val active = model.synthesisMode == mode
                    androidx.compose.material3.FilterChip(
                        selected = active, onClick = { model.chooseSynthesisMode(mode) },
                        label = { Text(tr(title)) }, enabled = !model.talkOn && !model.busy,
                    )
                }
            }
            Text(tr(when (model.synthesisMode) {
                "fast" -> "Starts sooner. Pronunciation may vary."
                "quality" -> "Full sentences and more natural pauses."
                else -> "Shorter first phrases with more detail than Fast."
            }), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        for (code in model.pcSpeakers.keys.sortedBy { language(it) }) {
            Row(Modifier.fillMaxWidth().clickable { editing = code }.padding(vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Text(language(code), Modifier.weight(1f))
                Text(selected(code).let { if (it.isEmpty()) defaultName(code) else label(it) },
                    color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.bodyMedium)
                Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = null)
            }
        }
    }
    val code = editing
    val options = model.pcSpeakers[code] ?: return
    androidx.compose.runtime.key(code, model.pcId) {
        val ctx = androidx.compose.ui.platform.LocalContext.current
        val scope = androidx.compose.runtime.rememberCoroutineScope()
        var loading by remember { mutableStateOf("") }
        var error by remember { mutableStateOf(false) }
        var playing by remember { mutableStateOf("") }
        val file = remember { java.io.File(ctx.cacheDir, "local-voice-preview.audio") }
        androidx.compose.runtime.DisposableEffect(Unit) {
            onDispose {
                if (model.clipPlaying(file)) model.stopSpeaking()
                file.delete()
            }
        }
        AlertDialog(
            onDismissRequest = { editing = "" },
            title = { Text(language(code)) },
            confirmButton = { TextButton(onClick = { editing = "" }) { Text(tr("Close")) } },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    for (id in listOf("") + options) {
                        Row(Modifier.fillMaxWidth().clickable { model.selectSpeaker(code, id) },
                            verticalAlignment = Alignment.CenterVertically) {
                            androidx.compose.material3.RadioButton(selected = selected(code) == id,
                                onClick = { model.selectSpeaker(code, id) })
                            Text(if (id.isEmpty()) defaultName(code) else label(id), Modifier.weight(1f))
                            if (id.isNotEmpty()) {
                                val active = playing == id && model.clipPlaying(file)
                                TextButton(enabled = loading.isEmpty() && !model.talkOn && !model.busy, onClick = {
                                    if (active) model.stopSpeaking() else scope.launch {
                                        if (model.clipPlaying(file)) model.stopSpeaking()
                                        loading = id
                                        error = false
                                        try {
                                            model.previewSpeaker(code,id,file)
                                            playing = id
                                        } catch (e: kotlinx.coroutines.CancellationException) { throw e }
                                        catch (_: Exception) { error = true }
                                        finally { loading = "" }
                                    }
                                }) {
                                    if (loading == id) CircularProgressIndicator(Modifier.size(18.dp),strokeWidth = 2.dp)
                                    else Text(if (active) tr("Stop") else tr("Listen"))
                                }
                            }
                        }
                    }
                    if (error) Text(tr("This audio could not be played."), color = MaterialTheme.colorScheme.error)
                }
            }
        )
    }
}

@Composable
private fun VoiceChoice(model: AppModel) {
    androidx.compose.runtime.LaunchedEffect(Unit) { model.loadVoice() }
    var open by remember { mutableStateOf(false) }
    val edge = model.voiceProvider == "edge"
    val shown = VOICES.firstOrNull { it.id == model.voiceName }?.label ?: model.voiceName
    val language = model.speechLanguage
    val languageName = Lang.available.firstOrNull { it.first == language }?.second ?: language
    Column(Modifier.fillMaxWidth().clickable(enabled = edge) { open = true }.padding(vertical = 6.dp)) {
        Text(tr("Hermes's voice"), style = MaterialTheme.typography.bodyLarge)
        Text(
            when {
                model.voiceProvider.isEmpty() -> tr("Shown when the phone is connected to the PC.")
                !edge -> tr("Hermes speaks through %s. That voice is chosen in Hermes on the PC.", model.voiceProvider)
                else -> tr("%s. Tap to change. Hermes on the PC speaks with the same voice.", shown)
            },
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (edge && model.voiceName.isNotEmpty() && !voiceSpeaks(model.voiceName, language)) {
            Text(tr("This voice does not speak %s. Choose another one.", languageName), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
        }
    }
    if (open) {
        var other by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { open = false },
            confirmButton = { TextButton(onClick = { open = false }) { Text(tr("Close")) } },
            title = { Text(tr("Hermes's voice")) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    if (language.isNotEmpty()) {
                        Text(
                            tr("Voices that do not speak %s are switched off. To use them, choose another language of voice conversations.", languageName),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(bottom = 6.dp),
                        )
                    }
                    for (voice in VOICES) {
                        // A voice that cannot speak the chosen language is shown, but cannot be chosen.
                        val speaks = voiceSpeaks(voice.id, language)
                        Row(
                            Modifier.fillMaxWidth().clickable(enabled = speaks) { model.changeVoice(voice.id) }.padding(vertical = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            androidx.compose.material3.RadioButton(
                                selected = model.voiceName == voice.id,
                                enabled = speaks,
                                onClick = { model.changeVoice(voice.id) },
                            )
                            Text(voice.label, color = MaterialTheme.colorScheme.onSurface.copy(alpha = if (speaks) 1f else 0.38f))
                        }
                    }
                    androidx.compose.material3.OutlinedTextField(
                        value = other,
                        onValueChange = { other = it },
                        singleLine = true,
                        label = { Text(tr("Another voice name")) },
                        placeholder = { Text("de-DE-ConradNeural") },
                        modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
                    )
                    TextButton(onClick = { model.changeVoice(other) }, enabled = other.isNotBlank() && voiceSpeaks(other.trim(), language)) { Text(tr("Use this name")) }
                    Text(
                        tr("Any voice of Microsoft's Edge speech service works, in any language. You hear a short sample after choosing."),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            },
        )
    }
}

@Composable
private fun DiagnosticRecordings(model: AppModel) {
    val context = androidx.compose.ui.platform.LocalContext.current
    androidx.compose.runtime.LaunchedEffect(model.talkOn, model.diagRecord) { model.refreshDiag() }
    if (model.diagCount == 0) return
    Text(
        tr("%s recordings on this phone, %s MB.", model.diagCount.toString(), model.diagMb.toString()),
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        TextButton(
            enabled = !model.diagBusy,
            onClick = {
                model.packLatestDiag { file ->
                    if (file != null) runCatching {
                        val uri = androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".files", file)
                        val send = android.content.Intent(android.content.Intent.ACTION_SEND)
                            .setType("application/zip")
                            .putExtra(android.content.Intent.EXTRA_STREAM, uri)
                            .addFlags(android.content.Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        send.clipData = android.content.ClipData.newRawUri("", uri)
                        context.startActivity(android.content.Intent.createChooser(send, null))
                    }
                }
            },
        ) { Text(tr("Share the latest")) }
        TextButton(enabled = !model.diagBusy, onClick = { model.deleteDiag() }) { Text(tr("Delete all")) }
    }
}

@Composable
private fun Choice(title: String, note: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            Text(note, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Switch(checked = checked, onCheckedChange = onChange)
    }
}

/** The parts the settings are divided into: the name of each, and a few words on what is in it. */
private enum class Section(val title: String, val about: String) {
    Pcs("PCs", "The PCs this phone is paired with, adding one, unpairing"),
    Check("Setup check", "What works on the PC, and how to fix what does not"),
    Look("Appearance", "Language, theme, colour, size of the text and of the buttons"),
    Chat("Chat", "Times, suggested messages, ideas for a new chat, approvals"),
    Voice("Voice", "Reading replies aloud, the voices, the language you speak"),
    Talk("Hands-free conversation", "Talking without tapping, interrupting, Bluetooth, pauses"),
    Notify("Notifications", "Being told when Hermes is done"),
    Privacy("Privacy", "What leaves your PC, cloud models"),
    Updates("About", "The version of the app and of the PC program, and how to reach the author"),
}

/**
 * One setting: the part it belongs to, the English phrases it can be found by, whether it is
 * offered at the moment, and what draws it.
 */
private class Setting(
    val section: Section,
    val words: List<String>,
    val offered: () -> Boolean = { true },
    val content: @Composable () -> Unit,
)

/** A setting that is a switch with a name and a note. */
private fun switch(
    section: Section, title: String, note: String, checked: () -> Boolean,
    offered: () -> Boolean = { true }, onChange: (Boolean) -> Unit,
) = Setting(section, listOf(title, note), offered) { Choice(tr(title), tr(note), checked(), onChange) }

/** Whether a setting has [query] in one of its phrases, in the language of the app or in English. */
private fun Setting.has(query: String): Boolean =
    words.any { tr(it).contains(query, ignoreCase = true) || it.contains(query, ignoreCase = true) } ||
        tr(section.title).contains(query, ignoreCase = true)

@Composable
private fun Note(text: String) {
    Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

/** One line of the setup check: a dot for how it stands, what was looked at, what was found, and what to do. */
@Composable
private fun CheckLine(state: String, title: String, detail: String, fix: String) {
    val colour = when (state) {
        "ok" -> androidx.compose.ui.graphics.Color(0xFF2E9E5B)
        "warn" -> androidx.compose.ui.graphics.Color(0xFFE0A800)
        else -> MaterialTheme.colorScheme.error
    }
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        androidx.compose.foundation.layout.Box(
            Modifier.padding(top = 7.dp).size(10.dp)
                .background(colour, androidx.compose.foundation.shape.CircleShape),
        )
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            androidx.compose.foundation.text.selection.SelectionContainer {
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (detail.isNotEmpty()) Text(detail, style = MaterialTheme.typography.bodyMedium)
                    if (fix.isNotEmpty()) Text(fix, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}

/** Every setting of the app, in the order of the screen. */
private fun settingsOf(model: AppModel, link: LinkState, onUnpair: () -> Unit): List<Setting> = listOf(
    // ---- PCs ----
    Setting(Section.Pcs, listOf("PCs", "Add a PC", "The app uses one PC at a time. Each PC has its own chats and its own models.")) {
        Column {
            for (pc in model.pcs) {
                Row(
                    Modifier.fillMaxWidth().clickable(enabled = !model.pcBusy) { model.usePc(pc.id) }.padding(vertical = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    androidx.compose.material3.RadioButton(selected = pc.id == model.pcId, onClick = null)
                    Column(Modifier.padding(start = 12.dp)) {
                        Text(pc.name.ifEmpty { tr("the PC") }, style = MaterialTheme.typography.bodyLarge)
                        Text(
                            pc.relay, fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
        Note(tr("The app uses one PC at a time. Each PC has its own chats and its own models."))
        OutlinedButton(enabled = !model.pcBusy, onClick = { model.addingPc = true }, modifier = Modifier.fillMaxWidth()) { Text(tr("Add a PC")) }
    },
    Setting(Section.Pcs, listOf("This phone is listed on the PC as")) {
        Fact(tr("This phone is listed on the PC as"), "${model.pairing.name}  (${model.pairing.deviceId})")
    },
    Setting(Section.Pcs, listOf("State")) {
        Fact(tr("State"), if (link.detail.isEmpty()) link.state else "${link.state}: ${link.detail}")
    },
    Setting(Section.Pcs, listOf("Relay address", "Test connection")) {
        if (model.pairing.paired) androidx.compose.runtime.key(model.pcId) { RelayAddress(model, link.online) }
    },
    Setting(Section.Pcs, listOf("Unpair this phone", "Unpair")) {
        OutlinedButton(enabled = !model.pcBusy, onClick = onUnpair, modifier = Modifier.fillMaxWidth()) {
            Text(if (model.pcs.size > 1) tr("Unpair from %s", model.pairing.pc.ifEmpty { tr("the PC") }) else tr("Unpair this phone"))
        }
    },

    // ---- Appearance ----
    Setting(Section.Look, listOf("Language")) { LanguageChoice() },
    Setting(Section.Look, listOf("Theme", "Light", "Dark")) {
        val context = androidx.compose.ui.platform.LocalContext.current
        Text(tr("Theme"), style = MaterialTheme.typography.bodyLarge)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((id, label) in listOf("system" to tr("Like the phone"), "light" to tr("Light"), "dark" to tr("Dark"))) {
                androidx.compose.material3.FilterChip(
                    selected = ThemeState.mode == id,
                    onClick = { ThemeState.chooseMode(context, id) },
                    label = { Text(label) },
                )
            }
        }
    },
    Setting(Section.Look, listOf("Colour")) {
        val context = androidx.compose.ui.platform.LocalContext.current
        Row(
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            for ((id, label, colour) in ThemeState.COLORS) {
                if (id == "device" && !ThemeState.deviceColorsAvailable) continue
                val chosen = ThemeState.color == id
                val fill = if (id == "device") {
                    androidx.compose.ui.graphics.Brush.sweepGradient(
                        listOf(Color(0xFF4F8EF7), Color(0xFF9B6CF2), Color(0xFFE5677F), Color(0xFFE9A23B), Color(0xFF4CB782), Color(0xFF4F8EF7)),
                    )
                } else {
                    androidx.compose.ui.graphics.SolidColor(colour)
                }
                Box(
                    Modifier.size(if (chosen) 40.dp else 34.dp)
                        .border(if (chosen) 3.dp else 0.dp, if (chosen) MaterialTheme.colorScheme.onSurface else Color.Transparent, CircleShape)
                        .padding(if (chosen) 5.dp else 0.dp)
                        .clip(CircleShape).background(fill)
                        .clickable(onClickLabel = tr(label)) { ThemeState.chooseColor(context, id) },
                )
            }
        }
        Note(tr("Colour: %s", tr(ThemeState.COLORS.firstOrNull { it.first == ThemeState.color }?.second ?: "")))
    },
    Setting(Section.Look, listOf("Text size", "The size of all text in the app, on top of the text size set in the phone.")) {
        val context = androidx.compose.ui.platform.LocalContext.current
        Text(tr("Text size"), style = MaterialTheme.typography.bodyLarge)
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for (size in ThemeState.TEXT_SIZES) {
                androidx.compose.material3.FilterChip(
                    selected = ThemeState.textScale == size,
                    onClick = { ThemeState.chooseTextScale(context, size) },
                    label = { Text("${Math.round(size * 100)} %") },
                )
            }
        }
        Note(tr("The size of all text in the app, on top of the text size set in the phone."))
    },
    Setting(
        Section.Look,
        listOf("Buttons and message field", "Compact", "Regular", "Large", "The size of the round buttons, of the small buttons under a message and of the message field in the chat."),
    ) {
        val context = androidx.compose.ui.platform.LocalContext.current
        Text(tr("Buttons and message field"), style = MaterialTheme.typography.bodyLarge)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((size, label) in ThemeState.CONTROL_SIZES) {
                androidx.compose.material3.FilterChip(
                    selected = ThemeState.controlScale == size,
                    onClick = { ThemeState.chooseControlScale(context, size) },
                    label = { Text(tr(label)) },
                )
            }
        }
        Note(tr("The size of the round buttons, of the small buttons under a message and of the message field in the chat."))
    },

    // ---- Chat ----
    switch(
        Section.Chat, "Show times",
        "Shows when each message was sent, how long each step ran, how long the answer took and how fast the model wrote it.",
        { model.showTimes },
    ) { model.changeShowTimes(it) },
    switch(
        Section.Chat, "Suggest next messages",
        "After an answer the model proposes up to three messages you might send next. Tap one to put it into the message field. This takes a second or two of the model's time after every answer. It works only when the chat's model runs on your PC: nothing is sent to a cloud model for it.",
        { model.suggest },
    ) { model.changeSuggest(it) },
    switch(
        Section.Chat, "Ideas for a new chat",
        "An empty chat offers a few beginnings of messages. Tap one to put it into the message field and complete it. They are part of the app: the model is not asked for them.",
        { model.starters },
    ) { model.changeStarters(it) },
    switch(
        Section.Chat, "Let Hermes act without asking",
        "Applies to new chats. When off, Hermes asks here before it runs commands that need approval.",
        { model.autoApprove },
    ) { model.changeAutoApprove(it) },

    // ---- Voice ----
    switch(
        Section.Voice, "Read replies aloud",
        "Every finished reply is spoken. Replies to voice messages are always spoken.",
        { model.speakReplies },
    ) { if (it != model.speakReplies) model.toggleSpeakReplies() },
    Setting(Section.Voice, listOf("Voice of the PC", "Voice generation", "Fast", "Balanced", "Quality")) { PcVoice(model) },
    switch(
        Section.Voice, "Real-time conversation",
        "Use a fixed PC voice and brief replies. Choose Short for adaptive pauses. Applies next conversation.",
        { model.realtime }, { !model.speakOnPhone && (model.realtimeAvailable || model.fishAvailable || model.realtime) },
    ) { model.changeRealtime(it) },
    switch(
        Section.Voice, "Realtime1-Mini",
        "In Model only conversations, send speech directly to Fish Audio on your PC. Uses OmniVoice and puts idle Qwen4 to sleep. Turn on Fast local recognition for captions and spoken controls. Applies next conversation.",
        { model.fishVoice && model.realtime }, { !model.speakOnPhone && (model.fishAvailable || model.fishVoice) },
    ) { model.changeFishVoice(it) },
    switch(
        Section.Voice, "Voice Lock",
        "Keep the same PC voice throughout each reply. If it fails, stop reading instead of switching voices.",
        { model.voiceLock }, { !model.speakOnPhone && (model.synthesisModes || model.voiceLock) },
    ) { model.changeVoiceLock(it) },
    switch(
        Section.Voice, "Fast local recognition",
        "Use the smaller Whisper model on this PC for hands-free conversations. It may miss more words. Applies next time you start talking.",
        { model.fastRecognition }, { model.fastRecognitionAvailable || model.fastRecognition },
    ) { model.changeFastRecognition(it) },
    Setting(
        Section.Voice,
        listOf(
            "Allow a voice from the internet",
            "Off: every voice you hear is made on your PC or on this phone, and no text is sent anywhere to be read aloud. On: what the PC has no voice for is sent to the speech service set up in Hermes.",
            "Hermes's voice",
        ),
    ) {
        Choice(
            tr("Allow a voice from the internet"),
            tr("Off: every voice you hear is made on your PC or on this phone, and no text is sent anywhere to be read aloud. On: what the PC has no voice for is sent to the speech service set up in Hermes."),
            model.onlineVoice,
        ) { model.changeOnlineVoice(it) }
        if (model.onlineVoice) VoiceChoice(model)
    },
    switch(
        Section.Voice, "Speak with the phone's own voice",
        "The phone reads everything itself, and no voice of the PC is used. When off, the phone's voice only reads what no other voice reads.",
        { model.speakOnPhone },
    ) { model.changeSpeakOnPhone(it) },
    Setting(Section.Voice, listOf("Language of voice conversations")) { ConversationLanguage(model) },

    // ---- Hands-free conversation ----
    switch(
        Section.Talk, "Hands-free conversation",
        "Tap the microphone once and just talk. The app hears when you pause, sends your words and speaks the answer while Hermes is still writing it. When off, the microphone records one message at a time.",
        { model.handsFree },
    ) { model.changeHandsFree(it) },
    switch(
        Section.Talk, "Interrupt by speaking",
        "Hermes stops talking when you start. The phone's own echo removal keeps the app from hearing itself. When off, the microphone waits until Hermes has finished, and you interrupt by tapping the conversation panel. A change applies to the next conversation.",
        { model.voiceInterrupt }, { model.handsFree },
    ) { model.changeVoiceInterrupt(it) },
    switch(
        Section.Talk, "Use Bluetooth hands-free in conversations",
        "In a car or with a headset, a conversation runs over the Bluetooth call connection, like a phone call. The car's own microphone and echo removal are used, so Hermes does not hear itself and you can interrupt it by voice. The sound is of telephone quality. When off, the music connection is used.",
        { model.btHandsFree }, { model.handsFree },
    ) { model.changeBtHandsFree(it) },
    switch(
        Section.Talk, "Prepare a new chat in advance",
        "When a conversation starts in a new chat, Hermes reads its instructions while you are still speaking, so that the first answer can come sooner. Turn this off if first answers are no faster with it.",
        { model.prepareChats }, { model.handsFree },
    ) { model.changePrepareChats(it) },
    switch(
        Section.Talk, "Play audio clips by themselves",
        "When Hermes sends an audio clip during a hands-free conversation, it is played after the answer. Say \"play it\" to hear the last clip again.",
        { model.autoPlayClips }, { model.handsFree },
    ) { model.changeAutoPlayClips(it) },
    Setting(
        Section.Talk,
        listOf("How long a pause means it is Hermes's turn", "Short answers faster but may cut in while you are thinking. Long waits for you, and feels slower."),
        { model.handsFree },
    ) {
        Text(tr("How long a pause means it is Hermes's turn"), style = MaterialTheme.typography.bodyLarge)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((ms, label) in listOf(800 to tr("Short"), 1100 to tr("Normal"), 1600 to tr("Long"))) {
                androidx.compose.material3.FilterChip(
                    selected = model.turnGap == ms,
                    onClick = { model.changeTurnGap(ms) },
                    label = { Text(label) },
                )
            }
        }
        Note(tr("Short answers faster but may cut in while you are thinking. Long waits for you, and feels slower."))
    },
    Setting(
        Section.Talk,
        listOf(
            "Start a conversation from outside the app",
            "Add the tile \"Talk to Hermes\" to the phone's quick settings, or press and hold the app's icon and choose \"Talk to Hermes\". One tap then opens the app and starts a conversation in a new chat.",
            "Add the tile",
        ),
    ) {
        val context = androidx.compose.ui.platform.LocalContext.current
        Text(tr("Start a conversation from outside the app"), style = MaterialTheme.typography.bodyLarge)
        Note(tr("Add the tile \"Talk to Hermes\" to the phone's quick settings, or press and hold the app's icon and choose \"Talk to Hermes\". One tap then opens the app and starts a conversation in a new chat."))
        if (android.os.Build.VERSION.SDK_INT >= 33) {
            OutlinedButton(onClick = { TalkTile.offer(context) }, modifier = Modifier.fillMaxWidth()) { Text(tr("Add the tile")) }
        }
    },
    Setting(
        Section.Talk,
        listOf(
            "Record conversations for diagnosis",
            "Records the microphone and everything the app plays during hands-free conversations, with a time log, to find out why the app hears itself, for example in a car. The recordings stay on this phone until you share one. About 4 MB a minute; a recording stops after 20 minutes.",
        ),
        { model.handsFree },
    ) {
        Choice(
            tr("Record conversations for diagnosis"),
            tr("Records the microphone and everything the app plays during hands-free conversations, with a time log, to find out why the app hears itself, for example in a car. The recordings stay on this phone until you share one. About 4 MB a minute; a recording stops after 20 minutes."),
            model.diagRecord,
        ) { model.changeDiagRecord(it) }
        DiagnosticRecordings(model)
    },

    // ---- Notifications ----
    Setting(
        Section.Notify,
        listOf(
            "Notify me when Hermes is done",
            "While Hermes works on something you sent, the app stays connected in the background and shows a small icon. You are told when the answer is ready or when Hermes needs your approval or has a question. When nothing is running, no connection is kept.",
            "Allow long tasks while the phone sleeps",
            "Android pauses the network of sleeping apps after a while. For tasks that run longer than about half an hour, allow Caduceus Link to run without battery restrictions. Without it you are told as soon as the phone wakes.",
        ),
    ) {
        Choice(
            tr("Notify me when Hermes is done"),
            tr("While Hermes works on something you sent, the app stays connected in the background and shows a small icon. You are told when the answer is ready or when Hermes needs your approval or has a question. When nothing is running, no connection is kept."),
            model.notify,
        ) { model.changeNotify(it) }
        if (model.notify) {
            val context = androidx.compose.ui.platform.LocalContext.current
            OutlinedButton(
                onClick = {
                    runCatching {
                        context.startActivity(
                            android.content.Intent(
                                android.provider.Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                                android.net.Uri.parse("package:" + context.packageName),
                            ),
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth(),
            ) { Text(tr("Allow long tasks while the phone sleeps")) }
            Note(tr("Android pauses the network of sleeping apps after a while. For tasks that run longer than about half an hour, allow Caduceus Link to run without battery restrictions. Without it you are told as soon as the phone wakes."))
        }
    },

    // ---- Privacy ----
    switch(
        Section.Privacy, "Allow cloud models",
        "Off: only models on your PC or in your home network are offered, and the app asks before a chat uses any other. On: a chat may also run on a model of an internet service set up in Hermes, and what you write in that chat is sent to that service. To pick the model, tap the title of a new chat.",
        { model.cloudModels },
    ) { model.changeCloudModels(it) },
    Setting(
        Section.Privacy,
        listOf(
            "Messages, pictures and voice are encrypted on this phone and decrypted only on your PC. The relay passes on sealed data and cannot read it. The app has no account, no analytics and no ads, and it contacts no other server by itself: only when you tap \"Check for updates\" does it ask GitHub for the newest version. Its source code is public.",
            "A paired phone can do in Hermes what you can do at the PC. If this phone is lost, remove it in Caduceus Link Desktop on the PC.",
        ),
    ) {
        Text(
            tr("Messages, pictures and voice are encrypted on this phone and decrypted only on your PC. The relay passes on sealed data and cannot read it. The app has no account, no analytics and no ads, and it contacts no other server by itself: only when you tap \"Check for updates\" does it ask GitHub for the newest version. Its source code is public."),
            style = MaterialTheme.typography.bodyMedium,
        )
        Text(
            tr("A paired phone can do in Hermes what you can do at the PC. If this phone is lost, remove it in Caduceus Link Desktop on the PC."),
            style = MaterialTheme.typography.bodyMedium,
        )
    },

    // ---- Setup check ----
    Setting(
        Section.Check,
        listOf(
            "Setup check", "Check now", "How to set up", "Model servers at home", "\"Model only\" chats", "Clean and temporary chats",
            "Speech to text", "Voice made on the PC",
        ),
    ) {
        val pc = model.pairing.pc.ifEmpty { tr("the PC") }
        // Looked at afresh when the part is opened, and when the PC or its program changes: an old finding may no longer hold.
        androidx.compose.runtime.LaunchedEffect(model.pcId, model.desktopVersion) { model.checkSetup() }
        Note(tr("Looks at every part between the phone and the model. Each line says what works, or what is missing and how to put it right. Nothing is sent to a model."))
        OutlinedButton(onClick = { model.checkSetup() }, enabled = !model.setupBusy, modifier = Modifier.fillMaxWidth()) {
            Text(tr(if (model.setupBusy) "Checking" else if (model.setupLines == null) "Check now" else "Check again"))
        }
        CheckLine(
            if (link.online) "ok" else "fail", tr("This phone and the PC"),
            if (link.online) tr("The phone is connected to %s.", pc) else tr("The phone is not connected to the PC."), "",
        )
        if (model.setupError.isNotEmpty()) {
            Text(model.setupError, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
        }
        model.setupLines?.forEach { CheckLine(it.state, tr(it.title), it.detail, it.fix) }
        model.desktopVersion?.takeIf { it.isNotEmpty() }?.let { version ->
            CheckLine(
                if (model.desktopOlder) "warn" else "ok", tr("The app and the PC program"),
                "Caduceus Link ${BuildInfo.VERSION}, Caduceus Link Desktop $version",
                if (model.desktopOlder) tr("Caduceus Link Desktop on %s is older than this app. Update it on the PC.", pc) else "",
            )
        }
        val pages = androidx.compose.ui.platform.LocalUriHandler.current
        OutlinedButton(
            onClick = { runCatching { pages.openUri("https://github.com/Artur86k/caduceus-link/blob/main/docs/DESKTOP.md") } },
            modifier = Modifier.fillMaxWidth(),
        ) { Text(tr("How to set up")) }
    },

    // ---- About: versions, updates, the author ----
    Setting(
        Section.Updates,
        listOf("Check for updates", "The check asks GitHub, where the app is published, for the newest version. It happens only when you tap the button."),
    ) {
        Text("Caduceus Link ${BuildInfo.VERSION}", style = MaterialTheme.typography.bodyLarge)
        val update = model.update
        OutlinedButton(
            onClick = { model.checkForUpdates() },
            enabled = update !is UpdateState.Checking,
            modifier = Modifier.fillMaxWidth(),
        ) { Text(if (update is UpdateState.Checking) tr("Checking") else tr("Check for updates")) }
        when (update) {
            is UpdateState.Newest -> Text(tr("You have the newest version."), style = MaterialTheme.typography.bodyMedium)
            is UpdateState.Failed -> Text(
                tr("Could not check: %s", update.why),
                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error,
            )
            is UpdateState.Newer -> {
                val browser = androidx.compose.ui.platform.LocalContext.current
                // A browser is asked for by its kind. An app that has made GitHub's addresses its own,
                // as GitHub's own app does, would show the page but not download the file.
                val open = { address: String ->
                    val view = android.content.Intent(android.content.Intent.ACTION_VIEW, android.net.Uri.parse(address))
                    val anyBrowser = android.content.Intent(android.content.Intent.ACTION_VIEW, android.net.Uri.fromParts("https", "", null))
                        .addCategory(android.content.Intent.CATEGORY_BROWSABLE)
                    runCatching { browser.startActivity(android.content.Intent(view).apply { selector = anyBrowser }) }
                        .onFailure { runCatching { browser.startActivity(view) } }
                    Unit
                }
                Text(tr("Version %s is available.", update.release.version), style = MaterialTheme.typography.bodyLarge)
                update.release.apk?.let { file ->
                    androidx.compose.material3.Button(onClick = { open(file) }, modifier = Modifier.fillMaxWidth()) { Text(tr("Download the app")) }
                }
                OutlinedButton(onClick = { open(update.release.page) }, modifier = Modifier.fillMaxWidth()) { Text(tr("What is new")) }
                Note(tr("Your browser downloads the file. Open it to install the new version over this one. Update Caduceus Link Desktop on the PC as well: it is on the same page."))
            }
            else -> {}
        }
        Note(tr("The check asks GitHub, where the app is published, for the newest version. It happens only when you tap the button."))
    },
    Setting(Section.Updates, listOf("Caduceus Link Desktop", "The program on the PC")) {
        val pc = model.pairing.pc.ifEmpty { tr("the PC") }
        val version = model.desktopVersion
        Text(tr("The program on the PC"), style = MaterialTheme.typography.bodyLarge)
        when {
            version == null -> Note(tr("Shown when the phone is connected to the PC."))
            version.isEmpty() -> Text(
                tr("Caduceus Link Desktop on %s is older than this app. Update it on the PC.", pc),
                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error,
            )
            else -> {
                Text(tr("Caduceus Link Desktop %1\$s on %2\$s", version, pc), style = MaterialTheme.typography.bodyMedium)
                if (model.desktopOlder) {
                    Text(
                        tr("Caduceus Link Desktop on %s is older than this app. Update it on the PC.", pc),
                        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error,
                    )
                }
            }
        }
    },
    Setting(Section.Updates, listOf("Contact", "GitHub Issues")) {
        val pages = androidx.compose.ui.platform.LocalUriHandler.current
        Text(tr("Contact"), style = MaterialTheme.typography.bodyLarge)
        OutlinedButton(
            onClick = { runCatching { pages.openUri("https://github.com/Artur86k/caduceus-link/issues") } },
            modifier = Modifier.fillMaxWidth(),
        ) { Text("GitHub Issues") }
    },
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsScreen(model: AppModel, onBack: () -> Unit) {
    val link by Link.state.collectAsState()
    var confirm by remember { mutableStateOf(false) }
    // The part that is open, by its name. None: the list of parts, with the search above it.
    var open by androidx.compose.runtime.saveable.rememberSaveable { mutableStateOf("") }
    var selected by androidx.compose.runtime.saveable.rememberSaveable(model.pcId) { mutableStateOf<String?>(null) }
    var expanded by remember(model.pcId, model.agents) { mutableStateOf(model.expandedGroups()) }
    var query by androidx.compose.runtime.saveable.rememberSaveable(model.pcId) { mutableStateOf("") }
    val section = Section.entries.firstOrNull { it.name == open }
    BackHandler(onBack = { if (section != null) open = "" else onBack() })
    val all = settingsOf(model, link) { confirm = true }
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(tr(section?.title ?: "Settings")) },
                navigationIcon = {
                    IconButton(onClick = { if (section != null) open = "" else onBack() }) { Icon(Icons.AutoMirrored.Filled.ArrowBack, tr("Back")) }
                },
            )
        },
    ) { padding ->
        Column(
            Modifier.fillMaxSize().padding(padding).verticalScroll(rememberScrollState()).padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(18.dp),
        ) {
            if (section != null) {
                for (s in all) if (s.section == section && s.offered()) s.content()
            } else {
            androidx.compose.material3.OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                singleLine = true,
                placeholder = { Text(tr("Search the settings")) },
                leadingIcon = { Icon(Icons.Filled.Search, null) },
                trailingIcon = {
                    if (query.isNotEmpty()) IconButton(onClick = { query = "" }) { Icon(Icons.Filled.Clear, tr("Clear the search")) }
                },
                shape = androidx.compose.foundation.shape.RoundedCornerShape(16.dp),
                modifier = Modifier.fillMaxWidth(),
            )
            val q = query.trim()
            if (q.isEmpty()) {
                Column {
                    for (s in Section.entries) {
                        Row(
                            Modifier.fillMaxWidth().clickable { open = s.name }.padding(vertical = 14.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(Modifier.weight(1f)) {
                                Text(tr(s.title), style = MaterialTheme.typography.titleMedium)
                                Note(tr(s.about))
                            }
                            Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        HorizontalDivider()
                    }
                }
                Text(
                    "Caduceus Link ${BuildInfo.VERSION}",
                    style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth(),
                )
            } else {
                // What is found is shown ready to use, under the name of its part. A setting that
                // depends on another one is found as well, so that it can be found at all.
                val found = all.filter { it.has(q) }
                if (found.isEmpty()) {
                    Text(tr("Nothing found."), color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                for (s in Section.entries) {
                    val here = found.filter { it.section == s }
                    if (here.isEmpty()) continue
                    Text(
                        tr(s.title), style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.fillMaxWidth().clickable { open = s.name },
                    )
                    for (one in here) one.content()
                    HorizontalDivider()
                }
            }
            }
        }
    }
    if (confirm) {
        AlertDialog(
            onDismissRequest = { confirm = false },
            title = { Text(if (model.pcs.size > 1) tr("Unpair from %s", model.pairing.pc.ifEmpty { tr("the PC") }) + "?" else tr("Unpair this phone?")) },
            text = {
                Text(
                    tr("The key on this phone is deleted. To connect again you need a new code from the PC.") +
                        if (model.pcs.size > 1) " " + tr("The other PCs stay paired.") else "",
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    confirm = false
                    val last = model.pcs.size <= 1
                    model.unpair()
                    if (last) onBack()
                }) { Text(tr("Unpair")) }
            },
            dismissButton = { TextButton(onClick = { confirm = false }) { Text(tr("Cancel")) } },
        )
    }
}

object BuildInfo {
    const val VERSION = BuildConfig.VERSION_NAME
}
