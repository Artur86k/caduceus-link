package app.caduceus

import android.graphics.BitmapFactory
import android.graphics.Paint
import android.graphics.Typeface
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.size
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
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
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min

private sealed interface Block {
    data class Prose(val text: String) : Block
    data class Code(val text: String) : Block
    data class Table(val rows: List<List<String>>) : Block
    data class Formula(val source: String) : Block
}

/** The cells of one row of a table. A bar inside a formula, as in $|x|$, parts nothing. */
private fun cells(line: String): List<String> {
    val t = line.trim()
    val held = Maths.SPAN.findAll(t).map { it.range }.toList()
    val out = ArrayList<String>()
    var start = 0
    for (i in t.indices) {
        if (t[i] == '|' && (i == 0 || t[i - 1] != '\\') && held.none { i in it }) {
            out += t.substring(start, i)
            start = i + 1
        }
    }
    out += t.substring(start)
    if (out.first().isBlank()) out.removeAt(0)
    if (out.isNotEmpty() && out.last().isBlank()) out.removeAt(out.lastIndex)
    return out.map { it.trim().replace("\\|", "|") }
}

/** Equations that a model sometimes writes without dollar signs around them. */
private val BARE = Regex("^\\\\begin\\{(equation|align|aligned|gather|gathered|multline|split|eqnarray|alignat|cases|array|[pbBvV]?matrix)\\*?\\}")

/**
 * Splits a reply into ordinary text, fenced code, tables and formulas that stand on their own
 * lines. A fence or a formula still open at the end is shown as far as it has come.
 */
private fun blocks(text: String): List<Block> {
    val out = ArrayList<Block>()
    val prose = StringBuilder()
    val code = StringBuilder()
    val table = ArrayList<List<String>>()
    var inCode = false
    var formula: StringBuilder? = null
    var closes = ""
    fun endProse() {
        if (prose.isNotBlank()) out += Block.Prose(prose.toString().trim('\n'))
        prose.clear()
    }
    fun endTable() {
        if (table.isNotEmpty()) out += Block.Table(table.toList())
        table.clear()
    }
    for (line in text.split('\n')) {
        val t = line.trim()
        val open = formula
        if (open != null) {
            // Inside a formula of several lines: up to the line that closes it.
            val end = line.indexOf(closes)
            val last = end >= 0 && line.substring(end + closes.length).isBlank()
            open.append('\n').append(if (!last) line else if (closes.startsWith("\\end")) line else line.substring(0, end))
            if (last) {
                if (open.isNotBlank()) out += Block.Formula(open.toString().trim())
                formula = null
            }
            continue
        }
        if (!inCode && t.startsWith("|")) {
            endProse()
            // The row of dashes under the header only tells a renderer where the header ends.
            if (!Regex("^[\\s|:-]+$").matches(line)) table += cells(line)
            continue
        }
        endTable()
        if (t.startsWith("```")) {
            if (inCode) {
                out += Block.Code(code.toString().trimEnd('\n'))
                code.clear()
            } else {
                endProse()
            }
            inCode = !inCode
            continue
        }
        if (!inCode) {
            val mark = if (t.startsWith("$$")) "$$" else if (t.startsWith("\\[")) "\\[" else null
            val bare = if (mark == null) BARE.find(t) else null
            if (mark != null) {
                val close = if (mark == "$$") "$$" else "\\]"
                val rest = t.substring(2)
                val end = rest.indexOf(close)
                if (end < 0) {
                    endProse()
                    formula = StringBuilder(rest)
                    closes = close
                    continue
                }
                if (rest.substring(end + 2).isBlank() && rest.substring(0, end).isNotBlank()) {
                    endProse()
                    out += Block.Formula(rest.substring(0, end).trim())
                    continue
                }
                // Text goes on after the formula: it stays in the line.
            } else if (bare != null) {
                val close = "\\end{" + bare.value.removePrefix("\\begin{")
                endProse()
                if (t.endsWith(close)) {
                    out += Block.Formula(t)
                } else {
                    formula = StringBuilder(t)
                    closes = close
                }
                continue
            }
        }
        (if (inCode) code else prose).append(line).append('\n')
    }
    endTable()
    if (inCode && code.isNotEmpty()) out += Block.Code(code.toString().trimEnd('\n'))
    if (!inCode) endProse()
    formula?.let { if (it.isNotBlank()) out += Block.Formula(it.toString().trim()) }
    return out
}

private val INLINE = Regex(
    "\\*\\*(.+?)\\*\\*|`([^`\\n]+)`|(?<![\\\\$])\\$\\$(.+?)\\$\\$|\\\\\\[(.+?)\\\\\\]|\\\\\\((.+?)\\\\\\)|" +
        "(?<![\\\\$])\\$(?!\\s)((?:\\\\.|[^$\\\\])+?)(?<!\\s)\\$(?!\\d)"
)
private val HEADING = Regex("^#{1,6}\\s+(.*)$")

/** A formula with the place it takes in a line of text. */
private class Inset(val id: String, val box: MBox, val height: Float, val baseline: Float)

private class Rich(val text: AnnotatedString, val insets: List<Inset>)

/**
 * Bold, inline code, headings and formulas. Everything else is shown as written. [px] is the
 * height of the letters, and [centre] how far above the baseline the middle of a line of them lies:
 * a formula is given a place around that middle, so that its own baseline meets the text's.
 */
private class RichBuilder(private val codeBackground: Color, private val px: Float, private val centre: Float) {
    private val out = AnnotatedString.Builder()
    private val insets = ArrayList<Inset>()

    fun build(text: String, bold: Boolean): Rich {
        val lines = text.split('\n')
        lines.forEachIndexed { n, raw ->
            val heading = HEADING.find(raw)
            val start = out.length
            line(heading?.groupValues?.get(1) ?: raw, bold || heading != null)
            if (bold || heading != null) out.addStyle(SpanStyle(fontWeight = FontWeight.Bold), start, out.length)
            if (n < lines.lastIndex) out.append('\n')
        }
        return Rich(out.toAnnotatedString(), insets)
    }

    private fun line(text: String, bold: Boolean) {
        var at = 0
        for (m in INLINE.findAll(text)) {
            out.append(text.substring(at, m.range.first))
            val g = m.groupValues
            when {
                g[1].isNotEmpty() -> {
                    val start = out.length
                    line(g[1], true)
                    out.addStyle(SpanStyle(fontWeight = FontWeight.Bold), start, out.length)
                }
                g[2].isNotEmpty() -> out.withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = codeBackground)) { append(g[2]) }
                else -> formula(g[3] + g[4] + g[5] + g[6], m.value, bold, alone = g[3].isNotEmpty() || g[4].isNotEmpty())
            }
            at = m.range.last + 1
        }
        out.append(text.substring(at))
    }

    private fun formula(source: String, written: String, bold: Boolean, alone: Boolean) {
        val boxes = if (alone) Maths.display(source, px)?.let { listOf(it) } else Maths.inline(source, px, bold)
        if (boxes.isNullOrEmpty()) {
            out.append(written)
            return
        }
        boxes.forEachIndexed { n, b ->
            val half = max(max(b.up - centre, b.down + centre), 1f)
            val id = "f${insets.size}"
            insets += Inset(id, b, half * 2f, half + centre)
            // A formula in pieces may go on in the next line between two of them, and nowhere else.
            if (n > 0) out.append('\u200B')
            out.appendInlineContent(id, if (n == 0) written else "\u2060") // copied, a formula is what the model wrote
        }
    }
}

/** How far above the baseline the middle of a line of text lies, as the text layout reckons it. */
private fun centreOf(px: Float): Float {
    val fm = Paint().apply { typeface = Typeface.DEFAULT; textSize = px }.fontMetricsInt
    return -(fm.ascent + fm.descent) / 2f
}

@Composable
private fun Paragraph(text: String, color: Color, style: TextStyle, bold: Boolean = false) {
    val density = LocalDensity.current
    val codeBackground = MaterialTheme.colorScheme.surfaceContainerHighest
    val px = with(density) { style.fontSize.toPx() }
    val rich = remember(text, px, codeBackground, bold) { RichBuilder(codeBackground, px, centreOf(px)).build(text, bold) }
    val ink = color.toArgb()
    val inline = remember(rich, ink, density) {
        rich.insets.associate { f ->
            f.id to InlineTextContent(
                Placeholder(
                    with(density) { ceil(f.box.w + 1f).toSp() }, with(density) { ceil(f.height).toSp() },
                    PlaceholderVerticalAlign.TextCenter,
                )
            ) {
                Canvas(Modifier.fillMaxSize()) { drawIntoCanvas { f.box.draw(it.nativeCanvas, 0f, f.baseline, ink) } }
            }
        }
    }
    Text(rich.text, color = color, style = style, inlineContent = inline)
}

/** A formula on its own line: in the middle, and moved sideways with a finger when it is wider than the screen. */
@Composable
private fun FormulaBlock(source: String, color: Color) {
    val density = LocalDensity.current
    val px = with(density) { 17.sp.toPx() }
    val box = remember(source, px) { Maths.display(source, px) }
    if (box == null) {
        Text(source, color = color, fontFamily = FontFamily.Monospace, fontSize = 13.sp, lineHeight = 18.sp)
        return
    }
    val ink = color.toArgb()
    val pad = with(density) { 6.dp.toPx() }
    Layout(
        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
        content = {
            Canvas(Modifier.fillMaxSize()) {
                drawIntoCanvas { box.draw(it.nativeCanvas, max((size.width - box.w) / 2f, 0f), pad + box.up, ink) }
            }
        },
    ) { measurables, constraints ->
        // At least as wide as the screen, so that a short formula stands in the middle of it.
        val w = max(ceil(box.w + 2f).toInt(), constraints.minWidth)
        val h = ceil(box.up + box.down + 2 * pad).toInt()
        val placeable = measurables[0].measure(Constraints.fixed(w, h))
        layout(w, h) { placeable.place(0, 0) }
    }
}

/**
 * A table: columns as wide as their widest cell, up to a limit, and long cells in several lines.
 * Wider than the screen, it is moved sideways with a finger.
 */
@Composable
private fun TableBlock(rows: List<List<String>>, color: Color) {
    val density = LocalDensity.current
    val columns = rows.maxOf { it.size }
    val limit = with(density) { 230.dp.roundToPx() }
    val between = with(density) { 16.dp.roundToPx() }
    val below = with(density) { 9.dp.roundToPx() }
    Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest, shape = RoundedCornerShape(8.dp)) {
        Layout(
            modifier = Modifier.horizontalScroll(rememberScrollState()).padding(10.dp),
            content = {
                for ((r, row) in rows.withIndex()) {
                    for (c in 0 until columns) Paragraph(row.getOrElse(c) { "" }, color, MaterialTheme.typography.bodyMedium, bold = r == 0)
                }
            },
        ) { measurables, _ ->
            val widths = IntArray(columns) { c ->
                rows.indices.maxOf { r -> min(measurables[r * columns + c].maxIntrinsicWidth(Constraints.Infinity), limit) }
            }
            val placed = measurables.mapIndexed { n, m -> m.measure(Constraints(maxWidth = max(widths[n % columns], 1))) }
            val heights = IntArray(rows.size) { r -> (0 until columns).maxOf { c -> placed[r * columns + c].height } }
            layout(widths.sum() + between * (columns - 1), heights.sum() + below * (rows.size - 1)) {
                var y = 0
                for (r in rows.indices) {
                    var x = 0
                    for (c in 0 until columns) {
                        placed[r * columns + c].place(x, y)
                        x += widths[c] + between
                    }
                    y += heights[r] + below
                }
            }
        }
    }
}

/** The small button in the corner of a piece of code that copies it. */
@Composable
private fun CopyCorner(text: String, modifier: Modifier) {
    val context = androidx.compose.ui.platform.LocalContext.current
    androidx.compose.foundation.layout.Box(
        modifier.padding(4.dp).size(26.dp).clip(RoundedCornerShape(6.dp))
            .background(MaterialTheme.colorScheme.surfaceContainerHighest.copy(alpha = 0.88f))
            .clickable(onClickLabel = tr("Copy the code")) { copyOut(context, text) },
        contentAlignment = androidx.compose.ui.Alignment.Center,
    ) {
        androidx.compose.material3.Icon(
            androidx.compose.ui.res.painterResource(R.drawable.ic_copy), tr("Copy the code"),
            Modifier.size(14.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
fun RichText(text: String, color: Color, modifier: Modifier = Modifier) {
    val parts = remember(text) { blocks(text) }
    val codeBackground = MaterialTheme.colorScheme.surfaceContainerHighest
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for (b in parts) {
            when (b) {
                is Block.Prose -> Paragraph(b.text, color, MaterialTheme.typography.bodyLarge)
                is Block.Table -> TableBlock(b.rows, color)
                is Block.Formula -> FormulaBlock(b.source, color)
                is Block.Code -> Surface(color = codeBackground, shape = RoundedCornerShape(8.dp)) {
                    androidx.compose.foundation.layout.Box(Modifier.fillMaxWidth()) {
                        Text(
                            b.text,
                            fontFamily = FontFamily.Monospace,
                            fontSize = 13.sp,
                            lineHeight = 18.sp,
                            softWrap = false,
                            modifier = Modifier.horizontalScroll(rememberScrollState()).padding(start = 10.dp, top = 10.dp, bottom = 10.dp, end = 38.dp),
                        )
                        CopyCorner(b.text, Modifier.align(androidx.compose.ui.Alignment.TopEnd))
                    }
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
