package app.caduceus

import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.Typeface
import kotlin.math.max
import kotlin.math.min

/*
 * Equations. A model writes them in the notation of TeX, between dollar signs: $\Delta f = \frac{1}{T_u}$.
 * This file reads that notation and draws it with the phone's own fonts: fractions, indices, roots,
 * sums, brackets that grow, matrices. Nothing is downloaded and no web view is used, so a formula
 * costs about as much as a word. What it does not know it shows as written.
 */

internal enum class MathKind { Ord, Op, Bin, Rel, Open, Close, Punct, Space }

/** A laid-out piece of a formula: [w] wide, [up] above its baseline and [down] below it. */
internal class MBox(
    val w: Float, val up: Float, val down: Float,
    val kind: MathKind = MathKind.Ord,
    val lean: Float = 0f, // how far a slanted letter reaches past its own width
    private val paint: (Canvas, Float, Float, Int) -> Unit,
) {
    fun draw(canvas: Canvas, x: Float, y: Float, color: Int) = paint(canvas, x, y, color)
}

internal object Maths {
    /** A formula inside the text, or one set on its own line; the pattern takes whole messages. */
    val SPAN = Regex("(?s)(?<![\\\\$])\\$\\$(.+?)\\$\\$|\\\\\\[(.+?)\\\\\\]|\\\\\\((.+?)\\\\\\)|(?<![\\\\$])\\$(?!\\s)((?:\\\\.|[^$\\\\\\n])+?)(?<!\\s)\\$(?!\\d)")

    private val cache = object : LinkedHashMap<String, List<MBox>>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, List<MBox>>?) = size > 300
    }

    /** A formula on its own line, at [px] letter height. Null when it cannot be read. */
    fun display(source: String, px: Float): MBox? = cached("d|$px|$source") {
        listOf(lay(parse(source), Ctx(px, 0, null, false)))
    }?.firstOrNull()

    /**
     * A formula inside a line of text. A long one comes in pieces, cut after its relations and
     * binary signs, so that it can go on in the next line the way a printed formula does.
     */
    fun inline(source: String, px: Float, bold: Boolean): List<MBox>? = cached("i|$px|$bold|$source") {
        val node = parse(source)
        val ctx = Ctx(px, 1, null, bold)
        val placed = place(if (node is Run) node.items else listOf(node), ctx)
        val whole = join(placed)
        if (whole.w < px * 9f) return@cached listOf(whole)
        val out = ArrayList<MBox>()
        var part = ArrayList<Placed>()
        for ((n, p) in placed.withIndex()) {
            part += if (part.isEmpty()) Placed(0f, p.box, p.kind) else p
            val cut = (p.kind == MathKind.Rel || p.kind == MathKind.Bin) && n < placed.lastIndex
            if (cut) {
                out += join(part, tail = placed[n + 1].gap)
                part = ArrayList()
            }
        }
        if (part.isNotEmpty()) out += join(part)
        out
    }

    private fun cached(key: String, make: () -> List<MBox>): List<MBox>? {
        cache[key]?.let { return it }
        val made = try {
            make()
        } catch (e: Exception) {
            return null
        } catch (e: StackOverflowError) {
            return null
        }
        cache[key] = made
        return made
    }

    /** The formula as plain signs in one line, for a voice or a notification: Δf = 1/T u. */
    fun plain(source: String): String = try {
        flat(parse(source)).replace(Regex("\\s+"), " ").trim()
    } catch (e: Exception) {
        source
    } catch (e: StackOverflowError) {
        source
    }

    /** A message with every formula in it turned into plain signs. */
    fun plainText(text: String): String =
        if (!text.contains('$') && !text.contains('\\')) text
        else SPAN.replace(text) { m -> " " + plain(m.groupValues.drop(1).first { it.isNotEmpty() }) + " " }
}

// ---- what a formula is made of ----

private enum class Face { Italic, Upright, Bold, BoldItalic, Mono }

private sealed interface Node
private data class Sym(
    val text: String, val kind: MathKind = MathKind.Ord, val face: Face? = null,
    val big: Boolean = false, // a sum, an integral: drawn larger
    val limits: Boolean = false, // its indices go above and below when the formula stands alone
) : Node
private data class Run(val items: List<Node>) : Node
private data class Script(val base: Node, val sub: Node?, val sup: Node?) : Node
private data class Frac(val num: Node, val den: Node, val bar: Boolean) : Node
private data class Root(val body: Node, val index: Node?) : Node
private data class Fence(val left: String, val right: String, val body: Node) : Node
private data class Accent(val mark: String, val body: Node) : Node
private data class Styled(val face: Face, val body: Node) : Node
private data class Grid(val rows: List<List<Node>>, val kind: String) : Node
private data class Gap(val em: Float) : Node
private data class Framed(val body: Node) : Node
private data class Pile(val base: Node, val over: Node?, val under: Node?) : Node

private val EMPTY = Run(emptyList())

// ---- the signs ----

private fun table(kind: MathKind, pairs: String): Map<String, Sym> =
    pairs.trim().split(Regex("\\s+")).chunked(2).associate { it[0] to Sym(it[1], kind) }

private val SIGNS: Map<String, Sym> = HashMap<String, Sym>().apply {
    putAll(table(MathKind.Ord, """
        alpha α beta β gamma γ delta δ epsilon ϵ varepsilon ε zeta ζ eta η theta θ vartheta ϑ iota ι kappa κ
        lambda λ mu μ nu ν xi ξ omicron ο pi π varpi ϖ rho ρ varrho ϱ sigma σ varsigma ς tau τ upsilon υ
        phi ϕ varphi φ chi χ psi ψ omega ω
        Gamma Γ Delta Δ Theta Θ Lambda Λ Xi Ξ Pi Π Sigma Σ Upsilon Υ Phi Φ Psi Ψ Omega Ω
        infty ∞ partial ∂ nabla ∇ forall ∀ exists ∃ nexists ∄ emptyset ∅ varnothing ∅ hbar ℏ ell ℓ Re ℜ Im ℑ
        aleph ℵ angle ∠ triangle △ neg ¬ lnot ¬ top ⊤ bot ⊥ prime ′ degree ° ldots … dots … dotsc … cdots ⋯
        dotsb ⋯ dotsm ⋯ vdots ⋮ ddots ⋱ therefore ∴ because ∵ surd √ square □ Box □ blacksquare ■
        checkmark ✓ imath ı jmath ȷ wp ℘ S § P ¶ pounds £ mho ℧ diamond ⋄ sharp ♯ flat ♭ natural ♮
        vert | Vert ‖ backslash \ lvert | rvert | lVert ‖ rVert ‖ textbackslash \ textbar | euro €
    """))
    putAll(table(MathKind.Rel, """
        leq ≤ le ≤ geq ≥ ge ≥ neq ≠ ne ≠ approx ≈ sim ∼ simeq ≃ cong ≅ equiv ≡ propto ∝ ll ≪ gg ≫
        in ∈ notin ∉ ni ∋ subset ⊂ supset ⊃ subseteq ⊆ supseteq ⊇ to → rightarrow → leftarrow ← gets ←
        leftrightarrow ↔ Rightarrow ⇒ Leftarrow ⇐ Leftrightarrow ⇔ implies ⇒ impliedby ⇐ iff ⇔ mapsto ↦
        longrightarrow → longleftarrow ← Longrightarrow ⇒ Longleftarrow ⇐ longleftrightarrow ↔
        Longleftrightarrow ⇔ uparrow ↑ downarrow ↓ updownarrow ↕ Uparrow ⇑ Downarrow ⇓ nearrow ↗ searrow ↘
        swarrow ↙ nwarrow ↖ perp ⊥ parallel ∥ mid ∣ nmid ∤ vdash ⊢ dashv ⊣ models ⊨ prec ≺ succ ≻
        preceq ≼ succeq ≽ doteq ≐ triangleq ≜ lesssim ≲ gtrsim ≳ leqslant ≤ geqslant ≥ nleq ≰ ngeq ≱
        asymp ≍ rightleftharpoons ⇌ hookrightarrow ↪ rightharpoonup ⇀ leadsto ⇝ coloneqq ≔ nsubseteq ⊈
        sqsubseteq ⊑ lt < gt > approxeq ≊ nsim ≁ ncong ≇ nparallel ∦
    """))
    putAll(table(MathKind.Bin, """
        pm ± mp ∓ times × cdot · div ÷ ast ∗ star ⋆ circ ∘ bullet ∙ cup ∪ cap ∩ setminus ∖ wedge ∧ land ∧
        vee ∨ lor ∨ oplus ⊕ ominus ⊖ otimes ⊗ odot ⊙ dagger † ddagger ‡ uplus ⊎ sqcup ⊔ sqcap ⊓ amalg ⨿
        ltimes ⋉ rtimes ⋊ bigtriangleup △ triangleleft ◁ triangleright ▷ wr ≀ centerdot ·
    """))
    putAll(table(MathKind.Open, "langle ⟨ lfloor ⌊ lceil ⌈ lbrace { lbrack ["))
    putAll(table(MathKind.Close, "rangle ⟩ rfloor ⌋ rceil ⌉ rbrace } rbrack ]"))
    put("colon", Sym(":", MathKind.Punct))
    for ((name, sign) in listOf(
        "sum" to "∑", "prod" to "∏", "coprod" to "∐", "bigcup" to "⋃", "bigcap" to "⋂", "bigoplus" to "⨁",
        "bigotimes" to "⨂", "bigvee" to "⋁", "bigwedge" to "⋀", "bigsqcup" to "⨆", "bigodot" to "⨀",
    )) put(name, Sym(sign, MathKind.Op, Face.Upright, big = true, limits = true))
    for ((name, sign) in listOf("int" to "∫", "iint" to "∬", "iiint" to "∭", "oint" to "∮", "smallint" to "∫"))
        put(name, Sym(sign, MathKind.Op, Face.Upright, big = true))
    for (name in "sin cos tan cot sec csc arcsin arccos arctan sinh cosh tanh coth log ln lg exp det dim ker deg arg gcd hom Pr sgn erf erfc sinc rect tr rank diag span Var Cov".split(' '))
        put(name, Sym(name, MathKind.Op, Face.Upright))
    for (name in "lim max min sup inf argmax argmin".split(' '))
        put(name, Sym(name.replace("arg", "arg "), MathKind.Op, Face.Upright, limits = true))
    put("limsup", Sym("lim sup", MathKind.Op, Face.Upright, limits = true))
    put("liminf", Sym("lim inf", MathKind.Op, Face.Upright, limits = true))
}

private val INTEGRALS = setOf("∫", "∬", "∭", "∮")

/** Commands that only say how large or where; the sign after them is drawn as it comes. */
private val IGNORED = setOf(
    "displaystyle", "textstyle", "scriptstyle", "scriptscriptstyle", "limits", "nolimits", "displaylimits",
    "nonumber", "notag", "big", "Big", "bigg", "Bigg", "bigl", "bigr", "Bigl", "Bigr", "biggl", "biggr",
    "Biggl", "Biggr", "bigm", "Bigm", "biggm", "Biggm", "middle", "hline", "centering", "allowbreak", "nobreak",
    "strut", "mathstrut", "relax", "normalsize", "small", "large", "Large", "hfill", "noindent", "protect",
    "left", "right", "rm", "it", "bf", "nolinebreak", "linebreak", "newline", "par",
)

private val SPACES = mapOf(
    "," to 3f / 18f, ":" to 4f / 18f, ">" to 4f / 18f, ";" to 5f / 18f, "!" to -3f / 18f, " " to 0.33f,
    "quad" to 1f, "qquad" to 2f, "enspace" to 0.5f, "enskip" to 0.5f, "thinspace" to 3f / 18f,
    "medspace" to 4f / 18f, "thickspace" to 5f / 18f, "negthinspace" to -3f / 18f, "space" to 0.33f, "nobreakspace" to 0.33f,
)

private val DELIMS = mapOf(
    "{" to "{", "}" to "}", "lbrace" to "{", "rbrace" to "}", "|" to "‖", "Vert" to "‖", "lVert" to "‖", "rVert" to "‖",
    "vert" to "|", "lvert" to "|", "rvert" to "|", "langle" to "⟨", "rangle" to "⟩", "lfloor" to "⌊", "rfloor" to "⌋",
    "lceil" to "⌈", "rceil" to "⌉", "lbrack" to "[", "rbrack" to "]", "backslash" to "\\",
)

private val HAS = Paint()

/** Letters of a special alphabet (ℝ, ℒ), where the phone has them; plain bold or slanted letters where it has not. */
private fun fancy(raw: String, kind: String): Node {
    val known = when (kind) {
        "bb" -> mapOf('C' to "ℂ", 'H' to "ℍ", 'N' to "ℕ", 'P' to "ℙ", 'Q' to "ℚ", 'R' to "ℝ", 'Z' to "ℤ")
        "cal" -> mapOf('B' to "ℬ", 'E' to "ℰ", 'F' to "ℱ", 'H' to "ℋ", 'I' to "ℐ", 'L' to "ℒ", 'M' to "ℳ", 'R' to "ℛ")
        else -> mapOf('C' to "ℭ", 'H' to "ℌ", 'I' to "ℑ", 'R' to "ℜ", 'Z' to "ℨ")
    }
    val fallback = if (kind == "bb") Face.Bold else Face.Italic
    return Run(raw.filterNot { it.isWhitespace() }.map { c ->
        val sign = known[c] ?: when {
            c in 'A'..'Z' -> String(Character.toChars((when (kind) { "bb" -> 0x1D538; "cal" -> 0x1D49C; else -> 0x1D504 }) + (c - 'A')))
            c in 'a'..'z' && kind != "cal" -> String(Character.toChars((if (kind == "bb") 0x1D552 else 0x1D51E) + (c - 'a')))
            c in '0'..'9' && kind == "bb" -> String(Character.toChars(0x1D7D8 + (c - '0')))
            else -> null
        }
        if (sign != null && HAS.hasGlyph(sign)) Sym(sign, face = Face.Upright) else Sym(c.toString(), face = fallback)
    })
}

// ---- reading ----

private class Parser(private val s: String) {
    private var i = 0
    private var depth = 0

    private fun eof() = i >= s.length
    private fun skipSpace() { while (i < s.length && s[i].isWhitespace()) i++ }

    /** Reads the command at a backslash and returns its name: letters, or one other sign. */
    private fun readCmd(): String {
        i++
        if (eof()) return ""
        val start = i
        if (s[i] in 'a'..'z' || s[i] in 'A'..'Z') {
            while (i < s.length && (s[i] in 'a'..'z' || s[i] in 'A'..'Z')) i++
        } else {
            i++
        }
        return s.substring(start, i)
    }

    private fun peekCmd(): String? {
        if (eof() || s[i] != '\\') return null
        val save = i
        val name = readCmd()
        i = save
        return name
    }

    fun whole(): Node {
        val parts = ArrayList<Node>()
        while (!eof()) {
            parts += block()
            if (eof()) break
            // Something that closes what was never opened: stepped over.
            if (s[i] == '}') i++ else when (readCmd()) {
                "right" -> delim()
                "end" -> rawArg()
            }
        }
        return if (parts.size == 1) parts[0] else Run(parts)
    }

    /** Lines parted by a double backslash and cells parted by "&", up to whatever closes them. */
    private fun block(): Node {
        if (++depth > 40) { i = s.length; depth--; return EMPTY }
        val rows = ArrayList<ArrayList<Node>>()
        var cells = ArrayList<Node>()
        while (true) {
            cells += row()
            if (eof()) break
            if (s[i] == '&') { i++; continue }
            val name = peekCmd()
            if (name == "\\" || name == "cr") {
                readCmd()
                Regex("\\s*\\[\\s*-?[\\d.]+\\s*(pt|em|ex|mm|cm|mu)\\s*]").matchAt(s, i)?.let { i = it.range.last + 1 }
                rows += cells
                cells = ArrayList()
                continue
            }
            break
        }
        rows += cells
        if (rows.size > 1 && rows.last().all { it is Run && it.items.isEmpty() }) rows.removeAt(rows.lastIndex)
        depth--
        return if (rows.size == 1 && rows[0].size == 1) rows[0][0] else Grid(rows, "lines")
    }

    private fun row(): Node {
        val out = ArrayList<Node>()
        while (true) {
            skipSpace()
            if (eof()) break
            val c = s[i]
            if (c == '}' || c == '&') break
            if (c == '\\') {
                val name = peekCmd()
                if (name == "\\" || name == "cr" || name == "right" || name == "end") break
            }
            val one = atom() ?: continue
            out += scripts(one)
        }
        return if (out.size == 1) out[0] else Run(out)
    }

    private fun scripts(first: Node): Node {
        var base = first
        var sub: Node? = null
        var sup: Node? = null
        while (true) {
            skipSpace()
            if (eof()) break
            val c = s[i]
            if (c == '^') {
                i++
                val a = arg()
                sup = if (sup == null) a else Run(listOf(sup, a))
            } else if (c == '_') {
                i++
                val a = arg()
                sub = if (sub == null) a else Run(listOf(sub, a))
            } else if (c == '\'' && sub == null && sup == null) {
                var n = 0
                while (!eof() && s[i] == '\'') { i++; n++ }
                base = Run(listOf(base, Sym("′".repeat(n))))
            } else if (c == '\\') {
                val name = peekCmd()
                if (name == "limits" || name == "nolimits") readCmd() else break
            } else {
                break
            }
        }
        return if (sub == null && sup == null) base else Script(base, sub, sup)
    }

    /** What a command takes: a group in braces, or the one sign that follows. */
    private fun arg(): Node {
        skipSpace()
        if (eof()) return EMPTY
        val c = s[i]
        return when {
            c == '{' -> group()
            c == '}' || c == '&' -> EMPTY
            c.isDigit() -> { i++; Sym(c.toString(), face = Face.Upright) }
            else -> atom() ?: EMPTY
        }
    }

    private fun group(): Node {
        i++
        val b = block()
        if (!eof() && s[i] == '}') i++
        return b
    }

    /** The text of a group in braces, as written. */
    private fun rawArg(): String {
        skipSpace()
        if (eof()) return ""
        if (s[i] != '{') {
            if (s[i] == '\\') { val start = i; readCmd(); return s.substring(start, i) }
            return s[i++].toString()
        }
        var level = 0
        val start = ++i
        while (i < s.length) {
            val c = s[i]
            if (c == '\\') { i += 2; continue }
            if (c == '{') level++
            if (c == '}') { if (level == 0) break; level-- }
            i++
        }
        i = min(i, s.length)
        val text = s.substring(start, i)
        if (!eof()) i++
        return text
    }

    private fun words(raw: String) = raw
        .replace(Regex("\\\\text(?:bf|it|rm|sf|tt|normal)?\\s*\\{([^{}]*)\\}"), "$1")
        .replace("\\ ", " ").replace("~", " ").replace(Regex("\\\\([%_&$#{}])"), "$1")
        .replace(Regex("\\\\[,;:!]"), " ").replace("$", "")

    private fun delim(): String {
        skipSpace()
        if (eof()) return "."
        if (s[i] == '\\') return DELIMS[readCmd()] ?: "."
        return when (val c = s[i++]) {
            '<' -> "⟨"
            '>' -> "⟩"
            else -> c.toString()
        }
    }

    private fun atom(): Node? {
        val c = s[i]
        when {
            c == '{' -> { val b = group(); return if (b is Run) b else Run(listOf(b)) }
            c == '^' || c == '_' -> return EMPTY // an index with nothing before it
            c == '\\' -> return command()
            c.isDigit() -> {
                val start = i
                while (i < s.length && (s[i].isDigit() || (s[i] == '.' && i + 1 < s.length && s[i + 1].isDigit()))) i++
                return Sym(s.substring(start, i), face = Face.Upright)
            }
        }
        val point = s.codePointAt(i)
        i += Character.charCount(point)
        return when (c) {
            '+' -> Sym("+", MathKind.Bin)
            '-' -> Sym("−", MathKind.Bin)
            '*' -> Sym("∗", MathKind.Bin)
            '=', '<', '>' -> Sym(c.toString(), MathKind.Rel)
            ':' -> Sym(":", MathKind.Rel)
            ',', ';' -> Sym(c.toString(), MathKind.Punct)
            '(', '[' -> Sym(c.toString(), MathKind.Open)
            ')', ']' -> Sym(c.toString(), MathKind.Close)
            '~' -> Gap(0.33f)
            '\'' -> Sym("′")
            '$' -> null
            else -> {
                val text = String(Character.toChars(point))
                Sym(text, when {
                    text in "×·±÷∓∗⋅∘∪∩∧∨⊕⊗" -> MathKind.Bin
                    text in "≠≈≤≥≡∼≃≅∝∈∉⊂⊆⊃⊇→←↔⇒⇐⇔↦≪≫" -> MathKind.Rel
                    else -> MathKind.Ord
                })
            }
        }
    }

    private fun command(): Node? {
        val name = readCmd()
        SIGNS[name]?.let { return it }
        SPACES[name]?.let { return Gap(it) }
        return when (name) {
            "frac", "dfrac", "tfrac", "cfrac" -> { val a = arg(); Frac(a, arg(), true) }
            "binom", "dbinom", "tbinom", "choose" -> { val a = arg(); Fence("(", ")", Frac(a, arg(), false)) }
            "sqrt" -> {
                skipSpace()
                var index: Node? = null
                if (!eof() && s[i] == '[') {
                    val end = s.indexOf(']', i)
                    if (end > 0) { index = Parser(s.substring(i + 1, end)).whole(); i = end + 1 }
                }
                Root(arg(), index)
            }
            "left" -> {
                val l = delim()
                val body = block()
                var r = "."
                if (peekCmd() == "right") { readCmd(); r = delim() }
                Fence(l, r, body)
            }
            "text", "textrm", "textnormal", "mbox", "hbox", "textup", "textsf", "intertext", "mathrm", "mathup", "mathsf", "operatorname" -> {
                if (name == "operatorname" && !eof() && s[i] == '*') i++
                val raw = rawArg()
                when {
                    name == "operatorname" -> Sym(words(raw).trim(), MathKind.Op, Face.Upright)
                    // \mathrm{d}x and \mathrm{kHz} are words; \mathrm{T_s} still has an index to set.
                    name.startsWith("math") && Regex("[\\\\^_{]").containsMatchIn(raw) -> Styled(Face.Upright, Parser(raw).whole())
                    else -> Sym(words(raw), face = Face.Upright)
                }
            }
            "textbf" -> Sym(words(rawArg()), face = Face.Bold)
            "textit", "emph" -> Sym(words(rawArg()), face = Face.Italic)
            "texttt", "mathtt" -> Sym(words(rawArg()), face = Face.Mono)
            "mathbf", "bold", "mathbfit" -> Styled(Face.Bold, arg())
            "boldsymbol", "bm", "pmb" -> Styled(Face.BoldItalic, arg())
            "mathit", "mathnormal" -> Styled(Face.Italic, arg())
            "mathbb" -> fancy(rawArg(), "bb")
            "mathcal", "mathscr" -> fancy(rawArg(), "cal")
            "mathfrak" -> fancy(rawArg(), "frak")
            "hat", "widehat", "bar", "overline", "vec", "overrightarrow", "tilde", "widetilde", "dot", "ddot",
            "underline", "check", "breve", "acute", "grave", "underbrace", "overbrace" -> Accent(name, arg())
            "boxed", "fbox" -> Framed(arg())
            "overset", "stackrel" -> { val over = arg(); Pile(arg(), over, null) }
            "underset" -> { val under = arg(); Pile(arg(), null, under) }
            "substack" -> arg()
            "not" -> {
                skipSpace()
                val next = if (eof()) null else atom()
                when {
                    next !is Sym -> next
                    next.text == "=" -> Sym("≠", MathKind.Rel)
                    next.text == "∈" -> Sym("∉", MathKind.Rel)
                    next.text == "≡" -> Sym("≢", MathKind.Rel)
                    else -> next.copy(text = next.text + "̸")
                }
            }
            "pmod" -> Run(listOf(Gap(0.5f), Sym("(", MathKind.Open), Sym("mod", face = Face.Upright), Gap(0.3f), arg(), Sym(")", MathKind.Close)))
            "bmod", "mod" -> Sym("mod", MathKind.Bin, Face.Upright)
            "tag" -> Run(listOf(Gap(1.5f), Sym("(" + words(rawArg()) + ")", face = Face.Upright)))
            "label", "vphantom", "hphantom", "phantom", "color", "vspace", "hspace", "hskip", "kern", "mspace", "mkern", "rule" -> {
                rawArg()
                if (name == "rule") rawArg()
                if (name == "hspace" || name == "hskip" || name == "kern" || name == "mspace" || name == "mkern") Gap(0.3f) else null
            }
            "textcolor", "colorbox" -> { rawArg(); arg() }
            "mathop", "mathord", "mathbin", "mathrel", "mathopen", "mathclose", "mathpunct", "mathinner", "cancel",
            "bcancel", "xcancel", "smash", "ensuremath", "displaystyle", "mathrlap", "mathllap", "mathclap" ->
                if (name == "displaystyle") null else arg()
            "begin" -> environment()
            "{" -> Sym("{", MathKind.Open)
            "}" -> Sym("}", MathKind.Close)
            "|" -> Sym("‖")
            "%", "$", "#", "&", "_" -> Sym(name)
            "" -> null
            else -> if (name in IGNORED) null else Sym("\\" + name, face = Face.Upright) // not known: shown as written
        }
    }

    private fun environment(): Node {
        val name = rawArg().trim().removeSuffix("*")
        var spec = ""
        if (name == "array" || name == "alignat" || name == "alignedat" || name == "tabular") spec = rawArg()
        Regex("\\s*\\[[tbc]]").matchAt(s, i)?.let { i = it.range.last + 1 }
        val body = block()
        if (peekCmd() == "end") { readCmd(); rawArg() }
        val rows = if (body is Grid && body.kind == "lines") body.rows else listOf(listOf(body))
        return Grid(rows, if (name == "array" || name == "tabular") "array:" + spec.filter { it in "lcr" } else name)
    }
}

private fun parse(source: String): Node = Parser(source).whole()

// ---- laying out ----

private class Ctx(val base: Float, val level: Int, val face: Face?, val bold: Boolean) {
    /** The letter height here: full size in a formula and in its fractions' first step, smaller in indices. */
    val em: Float get() = base * when (level) { 0, 1 -> 1f; 2 -> 0.72f; else -> 0.56f }
    val axis: Float get() = em * 0.26f // where a fraction's bar and a minus sign lie
    val rule: Float get() = max(em * 0.05f, 1f)
    fun script() = Ctx(base, if (level < 2) 2 else 3, face, bold)
    fun inner() = Ctx(base, min(level + 1, 3), face, bold)
    fun at(level: Int) = Ctx(base, level, face, bold)
    fun with(face: Face) = Ctx(base, level, face, bold)
}

private val paints = HashMap<String, Paint>()

private fun letters(face: Face, size: Float): Paint = paints.getOrPut("${face.ordinal}/$size") {
    Paint(Paint.ANTI_ALIAS_FLAG or Paint.SUBPIXEL_TEXT_FLAG).apply {
        typeface = when (face) {
            Face.Italic -> Typeface.create(Typeface.SERIF, Typeface.ITALIC)
            Face.Upright -> Typeface.SERIF
            Face.Bold -> Typeface.create(Typeface.SERIF, Typeface.BOLD)
            Face.BoldItalic -> Typeface.create(Typeface.SERIF, Typeface.BOLD_ITALIC)
            Face.Mono -> Typeface.MONOSPACE
        }
        textSize = size
    }
}

private fun pen(width: Float) = Paint(Paint.ANTI_ALIAS_FLAG).apply {
    style = Paint.Style.STROKE
    strokeWidth = width
    strokeCap = Paint.Cap.ROUND
    strokeJoin = Paint.Join.ROUND
}

/** Letters or a sign. With [centre] the sign is hung so that its middle lies that far above the baseline. */
private fun text(s: String, face: Face, size: Float, kind: MathKind = MathKind.Ord, centre: Float? = null): MBox {
    val p = letters(face, size)
    val w = p.measureText(s)
    val r = Rect()
    p.getTextBounds(s, 0, s.length, r)
    var up = max(-r.top, 0).toFloat()
    var down = max(r.bottom, 0).toFloat()
    var shift = 0f
    if (centre != null) {
        val half = (up + down) / 2f
        shift = -centre - (down - up) / 2f
        up = half + centre
        down = max(half - centre, 0f)
    }
    val slanted = face == Face.Italic || face == Face.BoldItalic
    return MBox(w, up, down, kind, if (slanted) max(r.right - w, 0f) else 0f) { c, x, y, color ->
        p.color = color
        c.drawText(s, x, y + shift, p)
    }
}

private fun isVariable(text: String): Boolean {
    if (text.isEmpty() || text.codePointCount(0, text.length) != 1) return false
    val c = text.codePointAt(0)
    return c in 'a'.code..'z'.code || c in 'A'.code..'Z'.code || c in 0x3B1..0x3C9 || c == 0x3D1 || c == 0x3D5 || c == 0x3D6 || c == 0x3F1 || c == 0x3F5
}

private class Placed(val gap: Float, val box: MBox, val kind: MathKind)

private const val THIN = 3f / 18f
private const val MEDIUM = 4f / 18f
private const val THICK = 5f / 18f

/** The room between two neighbours in a formula: wide around "=", narrower around "+", none in indices. */
private fun space(a: MathKind, b: MathKind, ctx: Ctx): Float {
    val small = ctx.level >= 2
    val em = ctx.em
    return when {
        a == MathKind.Rel && b == MathKind.Rel -> 0f
        a == MathKind.Rel || b == MathKind.Rel ->
            if (small || a == MathKind.Open || (a == MathKind.Rel && (b == MathKind.Close || b == MathKind.Punct))) 0f else em * THICK
        a == MathKind.Bin || b == MathKind.Bin -> if (small) 0f else em * MEDIUM
        a == MathKind.Punct -> if (small) 0f else em * THIN
        b == MathKind.Op -> if (a == MathKind.Ord || a == MathKind.Close || a == MathKind.Op) em * THIN else 0f
        a == MathKind.Op -> if (b == MathKind.Ord || b == MathKind.Op) em * THIN else 0f
        else -> 0f
    }
}

/** Lays a row's parts side by side. [lead] is what stands before the row, for a line that begins with "=". */
private fun place(items: List<Node>, ctx: Ctx, lead: MathKind? = null): List<Placed> {
    val out = ArrayList<Placed>()
    var prev = lead
    var lean = 0f
    for (n in items) {
        val b = lay(n, ctx)
        if (b.kind == MathKind.Space) { out += Placed(0f, b, MathKind.Space); lean = 0f; continue }
        var k = b.kind
        // A sign with nothing to its left is a sign of the number, not an operation: −x.
        if (k == MathKind.Bin && (prev == null || prev == MathKind.Bin || prev == MathKind.Rel || prev == MathKind.Open || prev == MathKind.Punct || prev == MathKind.Op)) k = MathKind.Ord
        // A slanted letter leans over what follows it: an upright bracket is moved out of its way.
        val clear = if (k == MathKind.Close || k == MathKind.Open || (k == MathKind.Ord && b.lean == 0f)) lean else 0f
        out += Placed((if (prev == null) 0f else space(prev, k, ctx)) + clear, b, k)
        prev = k
        lean = b.lean
    }
    return out
}

private fun join(parts: List<Placed>, kind: MathKind = MathKind.Ord, tail: Float = 0f): MBox {
    var w = 0f
    var up = 0f
    var down = 0f
    val xs = FloatArray(parts.size)
    parts.forEachIndexed { n, p ->
        w += p.gap
        xs[n] = w
        w += p.box.w
        up = max(up, p.box.up)
        down = max(down, p.box.down)
    }
    return MBox(w + tail, up, down, kind, parts.lastOrNull()?.box?.lean ?: 0f) { c, x, y, color ->
        parts.forEachIndexed { n, p -> p.box.draw(c, x + xs[n], y, color) }
    }
}

private fun items(n: Node): List<Node> = if (n is Run) n.items else listOf(n)

/** One thing above or below another, each centred: the limits of a sum. */
private fun pile(base: MBox, over: MBox?, under: MBox?, ctx: Ctx): MBox {
    val g = ctx.em * 0.12f
    val w = max(base.w, max(over?.w ?: 0f, under?.w ?: 0f))
    val up = base.up + (over?.let { g + it.down + it.up } ?: 0f)
    val down = base.down + (under?.let { g + it.up + it.down } ?: 0f)
    return MBox(w, up, down, base.kind) { c, x, y, color ->
        base.draw(c, x + (w - base.w) / 2f, y, color)
        over?.draw(c, x + (w - over.w) / 2f, y - base.up - g - over.down, color)
        under?.draw(c, x + (w - under.w) / 2f, y + base.down + g + under.up, color)
    }
}

private fun lay(n: Node, ctx: Ctx): MBox = when (n) {
    is Sym -> {
        val own = n.face ?: ctx.face ?: if (isVariable(n.text)) Face.Italic else Face.Upright
        val face = if (!ctx.bold) own else when (own) { Face.Italic -> Face.BoldItalic; Face.Upright -> Face.Bold; else -> own }
        if (n.big) {
            val grow = if (ctx.level == 0) (if (n.text in INTEGRALS) 1.9f else 1.5f) else if (ctx.level == 1) 1.15f else 1f
            text(n.text, face, ctx.em * grow, n.kind, centre = ctx.axis)
        } else {
            text(n.text, face, ctx.em, n.kind)
        }
    }
    is Gap -> MBox(ctx.em * n.em, 0f, 0f, MathKind.Space) { _, _, _, _ -> }
    is Run -> join(place(n.items, ctx))
    is Styled -> lay(n.body, ctx.with(n.face))
    is Script -> {
        val base = lay(n.base, ctx)
        val sc = ctx.script()
        val sup = n.sup?.let { lay(it, sc) }
        val sub = n.sub?.let { lay(it, sc) }
        val b = n.base
        val stacked = (b is Sym && b.limits && ctx.level == 0) || (b is Accent && (b.mark == "underbrace" || b.mark == "overbrace"))
        if (stacked) pile(base, sup, sub, ctx) else scripts(base, sup, sub, ctx)
    }
    is Frac -> {
        val ic = ctx.inner()
        val num = lay(n.num, ic)
        val den = lay(n.den, ic)
        val em = ctx.em
        val t = ctx.rule
        val a = ctx.axis
        val g = em * (if (ctx.level == 0) 0.16f else 0.10f)
        val side = em * 0.06f
        val w = max(num.w, den.w) + em * 0.24f
        val numY = a + t / 2f + g + num.down
        val denY = den.up + g + t / 2f - a
        val line = pen(t)
        MBox(w + 2 * side, numY + num.up, denY + den.down) { c, x, y, color ->
            num.draw(c, x + side + (w - num.w) / 2f, y - numY, color)
            den.draw(c, x + side + (w - den.w) / 2f, y + denY, color)
            if (n.bar) { line.color = color; c.drawLine(x + side, y - a, x + side + w, y - a, line) }
        }
    }
    is Root -> {
        val body = lay(n.body, ctx)
        val index = n.index?.let { lay(it, ctx.at(3)) }
        val em = ctx.em
        val t = ctx.rule
        val gap = em * 0.12f
        val up = body.up + gap + t
        val down = max(body.down, em * 0.06f)
        val sign = em * 0.52f + (up + down) * 0.06f
        val shift = max((index?.w ?: 0f) - em * 0.24f, 0f)
        val line = pen(t)
        val knee = down - (up + down) * 0.45f // how far below the baseline the short stroke begins; negative is above
        MBox(shift + sign + body.w + em * 0.1f, max(up, if (index != null) -knee + em * 0.14f + index.up + index.down else 0f), down) { c, x, y, color ->
            val x0 = x + shift
            val top = y - up + t / 2f
            line.color = color
            val p = Path()
            p.moveTo(x0 + em * 0.04f, y + knee + em * 0.05f)
            p.lineTo(x0 + em * 0.14f, y + knee)
            p.lineTo(x0 + sign * 0.62f, y + down)
            p.lineTo(x0 + sign, top)
            p.lineTo(x0 + sign + body.w + em * 0.08f, top)
            c.drawPath(p, line)
            body.draw(c, x0 + sign + em * 0.03f, y, color)
            index?.draw(c, x0 + em * 0.26f - index.w, y + knee - em * 0.14f - index.down, color)
        }
    }
    is Fence -> {
        val body = lay(n.body, ctx)
        val half = max(body.up - ctx.axis, body.down + ctx.axis)
        join(listOfNotNull(
            delimiter(n.left, half, ctx, MathKind.Open)?.let { Placed(0f, it, MathKind.Open) },
            Placed(0f, body, MathKind.Ord),
            delimiter(n.right, half, ctx, MathKind.Close)?.let { Placed(0f, it, MathKind.Close) },
        ))
    }
    is Accent -> accent(n, ctx)
    is Framed -> {
        val body = lay(n.body, ctx)
        val pad = ctx.em * 0.28f
        val line = pen(ctx.rule)
        MBox(body.w + 2 * pad, body.up + pad, body.down + pad) { c, x, y, color ->
            line.color = color
            c.drawRect(x + line.strokeWidth, y - body.up - pad + line.strokeWidth, x + body.w + 2 * pad - line.strokeWidth, y + body.down + pad - line.strokeWidth, line)
            body.draw(c, x + pad, y, color)
        }
    }
    is Pile -> pile(lay(n.base, ctx), n.over?.let { lay(it, ctx.script()) }, n.under?.let { lay(it, ctx.script()) }, ctx)
    is Grid -> grid(n, ctx)
}

/** An upper and a lower index to the right of their base. */
private fun scripts(base: MBox, sup: MBox?, sub: MBox?, ctx: Ctx): MBox {
    val em = ctx.em
    var u = 0f
    var d = 0f
    if (sup != null) u = max(max(em * 0.40f, base.up - em * 0.30f), sup.down + em * 0.22f)
    if (sub != null) d = max(max(em * 0.20f, base.down + em * 0.08f), sub.up - em * 0.34f)
    if (sup != null && sub != null) {
        val room = (u - sup.down) + (d - sub.up) // between the bottom of the upper and the top of the lower
        if (room < em * 0.12f) d += em * 0.12f - room
    }
    val supX = base.w + base.lean + em * 0.03f
    val subX = base.w + em * 0.02f
    val w = max(sup?.let { supX + it.w } ?: 0f, sub?.let { subX + it.w } ?: 0f) + em * 0.03f
    val up = max(base.up, sup?.let { u + it.up } ?: 0f)
    val down = max(base.down, sub?.let { d + it.down } ?: 0f)
    return MBox(w, up, down, base.kind) { c, x, y, color ->
        base.draw(c, x, y, color)
        sup?.draw(c, x + supX, y - u, color)
        sub?.draw(c, x + subX, y + d, color)
    }
}

/** A bracket as tall as what it holds. A small one is the font's own; a tall one is drawn. */
private fun delimiter(sign: String, half: Float, ctx: Ctx, kind: MathKind): MBox? {
    if (sign == "." || sign.isBlank()) return null
    val em = ctx.em
    if (half * 2f <= em * 1.3f) return text(sign, Face.Upright, em, kind)
    val w = em * when (sign) {
        "(", ")" -> 0.36f
        "[", "]", "⌊", "⌋", "⌈", "⌉" -> 0.32f
        "{", "}" -> 0.46f
        "|" -> 0.22f
        "‖" -> 0.36f
        "⟨", "⟩" -> 0.38f
        else -> return text(sign, Face.Upright, em, kind)
    }
    val a = ctx.axis
    val h = half + em * 0.06f
    val line = pen(max(em * 0.055f, 1.2f))
    return MBox(w, h + a, h - a, kind) { c, x, y, color ->
        line.color = color
        val top = y - a - h
        val bottom = y - a + h
        val mid = y - a
        val near = x + w * 0.22f
        val far = x + w * 0.78f
        // Opening signs are drawn; closing ones are the same shapes turned round.
        val closing = sign in ")]}⌋⌉⟩"
        val l = if (closing) far else near
        val r = if (closing) near else far
        val p = Path()
        when (sign) {
            "(", ")" -> {
                val bend = (l - 0.25f * r) / 0.75f
                p.moveTo(r, top)
                p.cubicTo(bend, top + h * 0.5f, bend, bottom - h * 0.5f, r, bottom)
            }
            "[", "]" -> { p.moveTo(r, top); p.lineTo(l, top); p.lineTo(l, bottom); p.lineTo(r, bottom) }
            "⌊", "⌋" -> { p.moveTo(l, top); p.lineTo(l, bottom); p.lineTo(r, bottom) }
            "⌈", "⌉" -> { p.moveTo(r, top); p.lineTo(l, top); p.lineTo(l, bottom) }
            "⟨", "⟩" -> { p.moveTo(r, top); p.lineTo(l, mid); p.lineTo(r, bottom) }
            "|" -> { p.moveTo(x + w / 2f, top); p.lineTo(x + w / 2f, bottom) }
            "‖" -> { p.moveTo(near, top); p.lineTo(near, bottom); p.moveTo(far, top); p.lineTo(far, bottom) }
            else -> {
                val cx = (l + r) / 2f
                val q = min(em * 0.25f, h / 2f)
                p.moveTo(r, top)
                p.quadTo(cx, top, cx, top + q)
                p.lineTo(cx, mid - q)
                p.quadTo(cx, mid, l, mid)
                p.quadTo(cx, mid, cx, mid + q)
                p.lineTo(cx, bottom - q)
                p.quadTo(cx, bottom, r, bottom)
            }
        }
        c.drawPath(p, line)
    }
}

/** A brace lying on its side, under or over a part of a formula. */
private fun lyingBrace(c: Canvas, x0: Float, x1: Float, y: Float, h: Float, line: Paint) {
    val cx = (x0 + x1) / 2f
    val q = min(kotlin.math.abs(h) / 2f, (x1 - x0) / 4f) * (if (h < 0) -1f else 1f)
    val r = kotlin.math.abs(q)
    val p = Path()
    p.moveTo(x0, y)
    p.quadTo(x0, y + q, x0 + r, y + q)
    p.lineTo(cx - r, y + q)
    p.quadTo(cx, y + q, cx, y + 2 * q)
    p.quadTo(cx, y + q, cx + r, y + q)
    p.lineTo(x1 - r, y + q)
    p.quadTo(x1, y + q, x1, y)
    c.drawPath(p, line)
}

private fun accent(n: Accent, ctx: Ctx): MBox {
    val body = lay(n.body, ctx)
    val em = ctx.em
    val t = ctx.rule
    val line = pen(t)
    when (n.mark) {
        "underline" -> return MBox(body.w, body.up, body.down + em * 0.12f + t, body.kind) { c, x, y, color ->
            body.draw(c, x, y, color)
            line.color = color
            c.drawLine(x, y + body.down + em * 0.1f, x + body.w, y + body.down + em * 0.1f, line)
        }
        "underbrace" -> return MBox(body.w, body.up, body.down + em * 0.36f, body.kind) { c, x, y, color ->
            body.draw(c, x, y, color)
            line.color = color
            lyingBrace(c, x, x + body.w, y + body.down + em * 0.08f, em * 0.26f, line)
        }
        "overbrace" -> return MBox(body.w, body.up + em * 0.36f, body.down, body.kind) { c, x, y, color ->
            body.draw(c, x, y, color)
            line.color = color
            lyingBrace(c, x, x + body.w, y - body.up - em * 0.08f, -em * 0.26f, line)
        }
    }
    val wide = n.mark == "overline" || n.mark == "widehat" || n.mark == "widetilde" || n.mark == "overrightarrow"
    val gap = em * 0.08f
    val mh = em * when (n.mark) { "bar", "overline" -> 0.02f; "dot", "ddot" -> 0.09f; else -> 0.14f }
    val reach = if (wide) max(body.w / 2f, em * 0.16f) else when (n.mark) {
        "bar" -> max(body.w * 0.38f, em * 0.16f)
        "vec" -> max(body.w * 0.42f, em * 0.22f)
        else -> em * 0.17f
    }
    val fill = Paint(Paint.ANTI_ALIAS_FLAG)
    return MBox(body.w, body.up + gap + mh + em * 0.03f, body.down, body.kind, body.lean) { c, x, y, color ->
        body.draw(c, x, y, color)
        line.color = color
        fill.color = color
        val cx = x + body.w / 2f + (if (wide) 0f else body.lean / 2f + em * 0.03f)
        val top = y - body.up - gap - mh
        val bottom = top + mh
        val p = Path()
        when (n.mark) {
            "hat", "widehat" -> { p.moveTo(cx - reach, bottom); p.lineTo(cx, top); p.lineTo(cx + reach, bottom) }
            "check" -> { p.moveTo(cx - reach, top); p.lineTo(cx, bottom); p.lineTo(cx + reach, top) }
            "breve" -> { p.moveTo(cx - reach, top); p.quadTo(cx, bottom + mh, cx + reach, top) }
            "acute" -> { p.moveTo(cx - reach / 2f, bottom); p.lineTo(cx + reach / 2f, top) }
            "grave" -> { p.moveTo(cx - reach / 2f, top); p.lineTo(cx + reach / 2f, bottom) }
            "tilde", "widetilde" -> {
                p.moveTo(cx - reach, bottom)
                p.cubicTo(cx - reach / 2f, top - mh * 0.6f, cx + reach / 2f, bottom + mh * 0.6f, cx + reach, top)
            }
            "vec", "overrightarrow" -> {
                val my = (top + bottom) / 2f
                p.moveTo(cx - reach, my); p.lineTo(cx + reach, my)
                p.moveTo(cx + reach - mh * 0.8f, top); p.lineTo(cx + reach, my); p.lineTo(cx + reach - mh * 0.8f, bottom)
            }
            "dot" -> c.drawCircle(cx, (top + bottom) / 2f, mh / 2f, fill)
            "ddot" -> { c.drawCircle(cx - mh, (top + bottom) / 2f, mh / 2f, fill); c.drawCircle(cx + mh, (top + bottom) / 2f, mh / 2f, fill) }
            else -> { p.moveTo(cx - reach, bottom); p.lineTo(cx + reach, bottom) } // a bar
        }
        c.drawPath(p, line)
    }
}

/** A matrix, a choice between cases, or lines of an equation set under one another. */
private fun grid(n: Grid, ctx: Ctx): MBox {
    val name = n.kind.substringBefore(':')
    val spec = n.kind.substringAfter(':', "")
    val em = ctx.em
    val matrix = name.endsWith("matrix") || name == "array"
    val cases = name == "cases" || name == "dcases" || name == "rcases"
    val columns = n.rows.maxOf { it.size }
    val paired = !matrix && !cases && columns > 1 // lines of an equation: right, left, right, left
    val cc = when {
        name == "smallmatrix" -> ctx.script()
        matrix || name == "cases" || name == "rcases" -> ctx.at(max(ctx.level, 1))
        else -> ctx
    }
    val cells = n.rows.map { row ->
        row.mapIndexed { c, cell -> if (paired && c % 2 == 1) join(place(items(cell), cc, MathKind.Ord)) else lay(cell, cc) }
    }
    val several = n.rows.size > 1
    val widths = FloatArray(columns) { c -> cells.maxOf { it.getOrNull(c)?.w ?: 0f } }
    val ups = FloatArray(cells.size) { r -> max(cells[r].maxOfOrNull { it.up } ?: 0f, if (several) cc.em * 0.70f else 0f) }
    val downs = FloatArray(cells.size) { r -> max(cells[r].maxOfOrNull { it.down } ?: 0f, if (several) cc.em * 0.22f else 0f) }
    val rowGap = em * (if (matrix || cases) 0.30f else 0.45f)
    fun before(c: Int): Float = if (c == 0) 0f else when {
        matrix -> cc.em * 0.9f
        cases -> em
        paired -> if (c % 2 == 1) 0f else em * 1.6f
        else -> em
    }
    val xs = FloatArray(columns)
    var w = 0f
    for (c in 0 until columns) { w += before(c); xs[c] = w; w += widths[c] }
    var h = 0f
    val ys = FloatArray(cells.size) // each row's baseline, from the top
    for (r in cells.indices) { if (r > 0) h += rowGap; ys[r] = h + ups[r]; h += ups[r] + downs[r] }
    val up = if (several) h / 2f + ctx.axis else ups[0]
    val down = h - up
    fun shift(c: Int, cell: MBox): Float = when {
        matrix && name == "array" -> when (spec.getOrNull(c)) { 'l' -> 0f; 'r' -> widths[c] - cell.w; else -> (widths[c] - cell.w) / 2f }
        matrix -> (widths[c] - cell.w) / 2f
        cases -> 0f
        paired -> if (c % 2 == 0) widths[c] - cell.w else 0f
        else -> (widths[c] - cell.w) / 2f
    }
    val body = MBox(w, up, down) { c, x, y, color ->
        for (r in cells.indices) for ((col, cell) in cells[r].withIndex()) cell.draw(c, x + xs[col] + shift(col, cell), y - up + ys[r], color)
    }
    val (left, right) = when (name) {
        "pmatrix" -> "(" to ")"
        "bmatrix" -> "[" to "]"
        "Bmatrix" -> "{" to "}"
        "vmatrix" -> "|" to "|"
        "Vmatrix" -> "‖" to "‖"
        "cases", "dcases" -> "{" to "."
        "rcases" -> "." to "}"
        else -> return body
    }
    val half = max(up - ctx.axis, down + ctx.axis)
    val pad = em * 0.1f
    return join(listOfNotNull(
        delimiter(left, half, ctx, MathKind.Open)?.let { Placed(0f, it, MathKind.Open) },
        Placed(pad, body, MathKind.Ord),
        delimiter(right, half, ctx, MathKind.Close)?.let { Placed(pad, it, MathKind.Close) },
    ))
}

// ---- as plain signs ----

private val RAISED = mapOf('0' to '⁰', '1' to '¹', '2' to '²', '3' to '³', '4' to '⁴', '5' to '⁵', '6' to '⁶', '7' to '⁷', '8' to '⁸', '9' to '⁹', '+' to '⁺', '−' to '⁻', 'n' to 'ⁿ')

private fun wrapped(text: String) = if (text.length > 1 && text.any { !it.isLetterOrDigit() }) "($text)" else text

private fun flat(n: Node): String = when (n) {
    is Sym -> if (n.text.startsWith("\\") && n.text.length > 1) n.text.drop(1) else n.text
    is Gap -> " "
    is Run -> buildString {
        for (item in n.items) {
            val text = flat(item)
            if (item is Sym && (item.kind == MathKind.Rel || item.kind == MathKind.Bin || item.kind == MathKind.Op)) append(' ').append(text).append(' ') else append(text)
        }
    }
    is Styled -> flat(n.body)
    is Script -> {
        val sup = n.sup?.let { flat(it).trim() }.orEmpty()
        flat(n.base) + (n.sub?.let { " " + flat(it).trim() + " " } ?: "") +
            (if (sup.isNotEmpty() && sup.all { it in RAISED }) sup.map { RAISED[it] }.joinToString("") else if (sup.isNotEmpty()) " $sup " else "")
    }
    is Frac -> wrapped(flat(n.num).trim()) + "/" + wrapped(flat(n.den).trim())
    is Root -> "√" + wrapped(flat(n.body).trim())
    is Fence -> (if (n.left == ".") "" else n.left) + flat(n.body) + (if (n.right == ".") "" else n.right)
    is Accent -> flat(n.body)
    is Framed -> flat(n.body)
    is Pile -> flat(n.base)
    is Grid -> n.rows.joinToString("; ") { row -> row.joinToString(" ") { flat(it) } }
}
