package app.caduceus

import android.graphics.BitmapFactory
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File

private sealed interface Block {
    data class Prose(val text: String) : Block
    data class Code(val text: String) : Block
}

/**
 * Splits a reply into ordinary text and fenced code. A fence still open at the end is code too.
 * A table is shown like code: in a fixed-width font that scrolls sideways, so its columns stay readable.
 */
private fun blocks(text: String): List<Block> {
    val out = ArrayList<Block>()
    val prose = StringBuilder()
    val code = StringBuilder()
    val table = ArrayList<List<String>>()
    var inCode = false
    fun endTable() {
        if (table.isEmpty()) return
        // Pad every cell to its column's width, so the columns line up in the fixed-width font.
        val columns = table.maxOf { it.size }
        val width = IntArray(columns) { c -> table.maxOf { row -> row.getOrElse(c) { "" }.length } }
        out += Block.Code(table.joinToString("\n") { row ->
            (0 until columns).joinToString("   ") { c -> row.getOrElse(c) { "" }.padEnd(width[c]) }.trimEnd()
        })
        table.clear()
    }
    for (line in text.split('\n')) {
        if (!inCode && line.trimStart().startsWith("|")) {
            if (prose.isNotBlank()) out += Block.Prose(prose.toString().trim('\n'))
            prose.clear()
            // The row of dashes under the header only tells a renderer where the header ends.
            if (!Regex("^[\\s|:-]+$").matches(line)) {
                table += line.trim().removePrefix("|").removeSuffix("|").split('|').map { it.trim().replace("**", "").replace("`", "") }
            }
            continue
        }
        endTable()
        if (line.trimStart().startsWith("```")) {
            if (inCode) {
                out += Block.Code(code.toString().trimEnd('\n'))
                code.clear()
            } else if (prose.isNotBlank()) {
                out += Block.Prose(prose.toString().trim('\n'))
                prose.clear()
            } else {
                prose.clear()
            }
            inCode = !inCode
            continue
        }
        (if (inCode) code else prose).append(line).append('\n')
    }
    endTable()
    if (inCode && code.isNotEmpty()) out += Block.Code(code.toString().trimEnd('\n'))
    if (!inCode && prose.isNotBlank()) out += Block.Prose(prose.toString().trim('\n'))
    return out
}

private val INLINE = Regex("\\*\\*(.+?)\\*\\*|`([^`\\n]+)`")
private val HEADING = Regex("^#{1,6}\\s+(.*)$")

/** Bold, inline code and headings. Everything else is shown as written. */
private fun inline(text: String, codeBackground: Color): AnnotatedString = buildAnnotatedString {
    val lines = text.split('\n')
    lines.forEachIndexed { n, raw ->
        val heading = HEADING.find(raw)
        val line = heading?.groupValues?.get(1) ?: raw
        val start = length
        var at = 0
        for (m in INLINE.findAll(line)) {
            append(line.substring(at, m.range.first))
            if (m.groupValues[1].isNotEmpty()) {
                withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(m.groupValues[1]) }
            } else {
                withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBackground)) { append(m.groupValues[2]) }
            }
            at = m.range.last + 1
        }
        append(line.substring(at))
        if (heading != null) addStyle(SpanStyle(fontWeight = FontWeight.Bold), start, length)
        if (n < lines.lastIndex) append('\n')
    }
}

@Composable
fun RichText(text: String, color: Color, modifier: Modifier = Modifier) {
    val parts = remember(text) { blocks(text) }
    val codeBackground = MaterialTheme.colorScheme.surfaceContainerHighest
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (b in parts) {
            when (b) {
                is Block.Prose -> Text(inline(b.text, codeBackground), color = color, style = MaterialTheme.typography.bodyLarge)
                is Block.Code -> Surface(color = codeBackground, shape = RoundedCornerShape(8.dp)) {
                    Text(
                        b.text,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 13.sp,
                        lineHeight = 18.sp,
                        softWrap = false,
                        modifier = Modifier.horizontalScroll(rememberScrollState()).padding(10.dp),
                    )
                }
            }
        }
    }
}

/** Loads a picture file off the main thread, reduced to about [maxSide] pixels. Null while loading or if unreadable. */
@Composable
fun rememberPicture(file: File, maxSide: Int = 1280): ImageBitmap? = produceState<ImageBitmap?>(null, file, file.length(), file.lastModified()) {
    value = withContext(Dispatchers.IO) {
        runCatching {
            val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            BitmapFactory.decodeFile(file.absolutePath, bounds)
            var sample = 1
            while (maxOf(bounds.outWidth, bounds.outHeight) / (sample * 2) >= maxSide) sample *= 2
            BitmapFactory.decodeFile(file.absolutePath, BitmapFactory.Options().apply { inSampleSize = sample })?.asImageBitmap()
        }.getOrNull()
    }
}.value
