package app.caduceus

import java.text.Normalizer

/** Applied only to live clarification prompts. An approval never passes through this parser. */
internal object ChoiceSpeech {
    sealed interface Answer
    data class Pick(val indices: Set<Int>, val confirm: Boolean = false) : Answer
    object Confirm : Answer
    object Repeat : Answer
    object Unknown : Answer

    private val marks = Regex("\\p{Mn}+")
    private val separators = Regex("[^\\p{L}\\p{N}]+")
    private fun plain(s: String) = separators.replace(
        Normalizer.normalize(s.lowercase(), Normalizer.Form.NFD).replace(marks, ""), " "
    ).trim()

    fun label(s: String) = s.removeSuffix(" (Recommended)").trim()

    // Hermes offers up to four buttons. Digits also work with larger lists.
    private val numbers = listOf(
        "one first 1st uno una primero primera un une premier premiere eins ein erste ersten один одна первый первая первое перший перша перше одне 一 壹",
        "two second 2nd dos segundo segunda deux deuxieme seconde zwei zweite zweiten два две второй вторую вторая второе два другий друга друге дві 二 两 兩 贰",
        "three third 3rd tres tercero tercera trois troisieme drei dritte dritten три третий третья третье третью третій третя третє 三 叁",
        "four fourth 4th cuatro cuarto cuarta quatre quatrieme vier vierte vierten четыре четвертый четвертая четвертое четвертую чотири четвертий четверта четверте 四 肆",
    ).flatMapIndexed { i, words -> words.split(" ").map { plain(it) to i } }.toMap()
    private val prefix = Regex("^(?:(?:i choose|i pick|choose|pick|select|the|option|options|choice|choices|number|numbers|вариант|варианты|номер|выбираю|варіант|обираю|opcion|opion|opciones|numero|la|le|choix|die|nummer|auswahl) )+")
    private val suffix = Regex(" (?:one|please|вариант|варіант|option|opcion|bitte|пожалуйста)$")
    private val chinese = Regex("^(?:我选|我選|选择|選擇|选项|選項|第|选|選)+ *| *(?:个|個|项|項|号|號)$")
    private val split = Regex("\\s*(?:[,，、;]|\\b(?:and|plus|и|і|та|y|et|und)\\b|和|与|與)\\s*")
    private val confirm = setOf("confirm", "confirm selection", "done", "подтвердить", "подтверждаю", "готово",
        "підтвердити", "підтверджую", "bestatigen", "fertig", "confirmar", "confirmo", "confirmer", "je confirme", "确认", "確認", "确定", "確定")
    private val repeat = setOf("repeat", "repeat options", "repeat choices", "say that again", "повтори", "повтори варианты",
        "повторити", "повтори варіанти", "wiederholen", "repite", "repetir", "repete", "repeter", "重复", "重複", "再说一遍", "再說一遍")

    fun parse(heard: String, choices: List<String>, multi: Boolean): Answer {
        val raw = heard.trim().trimEnd('.', '!', '?', '。', '！', '？')
        val text = plain(raw)
        if (text.isEmpty()) return Unknown
        val names = choices.map { plain(label(it)) }
        fun match(part: String): Int? {
            val p = plain(part)
            if (p.isBlank()) return null
            val clean = p.replace(prefix, "").replace(chinese, "").trim()
            val value = if (clean.contains(' ')) clean.replace(suffix, "") else clean
            val index = value.toIntOrNull()?.let { if (it in 1..names.size) it - 1 else return null }
                ?: numbers[value]?.takeIf { it in names.indices }
            // An explicit number takes priority over a label such as "Numbers".
            if (index != null && clean != p) return index
            val hits = names.indices.filter { names[it].isNotEmpty() && (names[it] == p || names[it] == value || plain(choices[it]) == p) }
            if (hits.isNotEmpty()) return hits.singleOrNull()
            return index
        }
        // Match a whole label before splitting a name such as "Food and drink".
        match(raw)?.let { return Pick(setOf(it)) }
        if (text in repeat) return Repeat
        if (!multi) return Unknown
        if (text in confirm) return Confirm
        val parts = split.split(raw.lowercase()).filter { it.isNotBlank() }
        val finish = parts.size > 1 && plain(parts.last()) in confirm
        val selected = (if (finish) parts.dropLast(1) else parts).map { match(it) ?: return Unknown }.toSet()
        return if (selected.isEmpty()) Unknown else Pick(selected, finish)
    }
}
