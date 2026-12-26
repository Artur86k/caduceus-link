package app.caduceus

// Older Hermes versions wrapped a picture path in the vision description.
private val legacyPicture =
    Regex("(?s)\\[The user sent an image~.*?\\]\\s*\\[If you need a closer look, use vision_analyze with image_url: (.+?) ~\\]\\s*")

// Hermes now stores an @image: line before or after the user's words.
// Only consume standalone local paths. Never download web links or examples in prose.
private val localImage = Regex("""(?:[A-Za-z]:[\\/]|/(?!/)).+\.(?:png|jpe?g|webp|gif|bmp|heic|heif|avif)""", RegexOption.IGNORE_CASE)

fun splitSentPictures(content: String): Pair<String, List<String>> {
    val paths = linkedSetOf<String>()
    val text = legacyPicture.replace(content) {
        paths += it.groupValues[1].trim()
        ""
    }
    if ("@image:" !in text) return text.trim() to paths.toList()
    val remaining = text.lineSequence().filterNot { line ->
        val marker = line.trim()
        if (!marker.startsWith("@image:")) return@filterNot false
        val value = marker.removePrefix("@image:").trim()
        val path = when {
            value.length >= 2 && value.first() in "`'\"" && value.last() == value.first() -> value.drop(1).dropLast(1)
            value.any { it.isWhitespace() } -> return@filterNot false
            else -> value
        }
        if (!localImage.matches(path)) return@filterNot false
        paths += path
        true
    }
    return remaining.joinToString("\n").trim() to paths.toList()
}
