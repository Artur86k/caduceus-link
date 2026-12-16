package app.caduceus

import android.content.Intent
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun MessageActions(text: String, onFind: () -> Unit) {
    val context = LocalContext.current
    var open by remember { mutableStateOf(false) }
    Box {
        IconButton(onClick = { open = true }, modifier = Modifier.size(36.dp)) {
            Icon(Icons.Filled.MoreVert, tr("Message actions"), Modifier.size(20.dp))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            DropdownMenuItem(text = { Text(tr("Copy")) }, onClick = {
                open = false
                copyOut(context, text)
            })
            DropdownMenuItem(text = { Text(tr("Share")) }, onClick = {
                open = false
                val send = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text)
                context.startActivity(Intent.createChooser(send, tr("Share")))
            })
            DropdownMenuItem(text = { Text(tr("Find in chat")) }, onClick = {
                open = false
                onFind()
            })
        }
    }
}

private data class Hit(val index: Int, val text: String, val start: Int)

@Composable
internal fun FindInChat(messages: List<Item>, dismiss: () -> Unit, jump: (Int) -> Unit) {
    var query by remember { mutableStateOf("") }
    val term = query.trim()
    val hits = if (term.isEmpty()) emptyList() else messages.mapIndexedNotNull { index, item ->
        val text = when (item) {
            is UserItem -> item.text
            is AssistantItem -> withoutMediaLines(item.text)
            else -> return@mapIndexedNotNull null
        }
        val start = text.indexOf(term, ignoreCase = true)
        if (start < 0) null else Hit(index, text, start)
    }
    AlertDialog(
        onDismissRequest = dismiss,
        title = { Text(tr("Find in chat")) },
        text = {
            Column {
                OutlinedTextField(query, { query = it }, singleLine = true, modifier = Modifier.fillMaxWidth(),
                    label = { Text(tr("Find in chat")) })
                if (term.isNotEmpty()) Text(tr("Matching messages (%d)", hits.size), Modifier.padding(vertical = 8.dp))
                LazyColumn(Modifier.heightIn(max = 300.dp)) {
                    items(hits) { hit ->
                        val from = (hit.start - 32).coerceAtLeast(0)
                        val to = (hit.start + term.length + 80).coerceAtMost(hit.text.length)
                        val excerpt = buildAnnotatedString {
                            if (from > 0) append("…")
                            val offset = length + hit.start - from
                            append(hit.text.substring(from, to).replace('\n', ' '))
                            addStyle(SpanStyle(fontWeight = FontWeight.Bold), offset, offset + term.length)
                            if (to < hit.text.length) append("…")
                        }
                        Text(excerpt, Modifier.fillMaxWidth().clickable { jump(hit.index) }.padding(vertical = 10.dp),
                            maxLines = 4, overflow = TextOverflow.Ellipsis)
                    }
                }
            }
        },
        confirmButton = { TextButton(onClick = dismiss) { Text(tr("Close")) } },
    )
}
