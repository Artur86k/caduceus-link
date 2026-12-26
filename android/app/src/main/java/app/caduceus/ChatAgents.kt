package app.caduceus

import org.json.JSONObject

/** The empty profile is the gateway's default. Phone-only rows never reach Hermes. */
const val PHONE_GROUP = "#phone"
data class ChatAgent(val id: String, val label: String)

fun agentKind(id: String) = when (id) {
    PHONE_GROUP -> ChatKind.Raw
    "clean" -> ChatKind.Clean
    else -> ChatKind.Hermes
}

fun agentLabel(id: String) = when (id) {
    "" -> "Hermes"
    PHONE_GROUP -> tr("Model only")
    else -> id.replaceFirstChar { it.uppercase() }
}

fun initialAgents() = listOf("", "clean").map { ChatAgent(it, agentLabel(it)) }

fun parseAgents(reply: JSONObject): List<ChatAgent> {
    val entries = reply.optJSONArray("profiles") ?: return emptyList()
    val roster = LinkedHashMap<String, ChatAgent>()
    for (n in 0 until entries.length()) {
        val item = entries.optJSONObject(n) ?: continue
        val name = item.str("name").trim()
        val id = if (item.optBoolean("is_default") || name == "default") "" else name
        if (name.isBlank() || id.any { it in "#:/?&@" || it.isISOControl() }) continue
        val title = item.optJSONObject("ui_meta")?.optJSONObject("hermes-bots")?.str("title").orEmpty()
        val label = title.trim().ifBlank { item.str("display_name").trim() }.ifBlank { agentLabel(id) }
        roster[id] = ChatAgent(id, label.take(80))
    }
    if (roster.isEmpty()) return emptyList()
    return listOf(roster[""] ?: ChatAgent("", "Hermes")) +
        roster.values.filter { it.id.isNotEmpty() }.sortedBy { it.label.lowercase() }
}

fun JSONObject.forAgent(profile: String): JSONObject = apply {
    if (profile.isNotEmpty() && !has("profile")) put("profile", profile)
}
