package app.caduceus

// Run on a JVM with ChoiceSpeech.kt. No Android framework or live model required.
fun main() {
    val labels = listOf("Greetings (Recommended)", "Numbers", "Food and drink", "Travel")
    fun test(s: String, expected: ChoiceSpeech.Answer, multi: Boolean = false) {
        val result = ChoiceSpeech.parse(s, labels, multi)
        check(result == expected) { "$s returned $result, expected $expected" }
    }
    fun pick(vararg indices: Int) = ChoiceSpeech.Pick(indices.toSet())
    for (s in listOf("Option two.", "2", "the second one", "number 2", "Numbers!", "Второй вариант",
        "Вариант два", "варіант два", "Die zweite Option", "opción dos", "la deuxième", "第二个", "选项二",
        "Option 2.", "Opion dos.", "Вариант 2.", "Варіант 2")) {
        test(s, pick(1))
    }
    test("Greetings", pick(0))
    test("Greetings recommended", pick(0))
    test("Food and drink", pick(2), true)
    test("1 and 3", pick(0, 2), true)
    test("numbers and travel", pick(1, 3), true)
    test("one, two and confirm", ChoiceSpeech.Pick(setOf(0, 1), true), true)
    test("一和三", pick(0, 2), true)
    test("confirm", ChoiceSpeech.Confirm, true)
    test("подтверждаю", ChoiceSpeech.Confirm, true)
    test("repeat", ChoiceSpeech.Repeat)
    for (s in listOf("1 and 2", "five", "0", "42", "don't choose two", "confirm", " ", "2.5", "not food")) {
        test(s, ChoiceSpeech.Unknown)
    }
    test("one and five", ChoiceSpeech.Unknown, true)
    check(ChoiceSpeech.parse("Tea", listOf("Tea", "Tea"), false) == ChoiceSpeech.Unknown)
    println("Choice speech tests passed")
}
