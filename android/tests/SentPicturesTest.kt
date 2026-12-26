package app.caduceus

// Run with SentPictures.kt on the JVM.
fun main() {
    val win = """C:\Hermes\cache\documents\native-inputs\abc\upload_photo.jpg"""
    val linux = "/home/test/photo 2.PNG"
    fun expect(input: String, caption: String, vararg paths: String) {
        val result = splitSentPictures(input)
        check(result == (caption to paths.toList())) { "Unexpected split: $result" }
    }
    expect("My picture\r\n@image:$win", "My picture", win)
    expect("@image:$win", "", win)
    expect("@image:$win\nCaption\n@image:$win", "Caption", win)
    for (q in listOf("`", "'", "\"")) {
        expect("@image:$q$linux$q\n@image:$win\nTwo photos", "Two photos", linux, win)
    }
    expect("@file:/tmp/data.csv\nCaption\n@image:$win", "@file:/tmp/data.csv\nCaption", win)
    expect("[The user sent an image~ photo]\n[If you need a closer look, use vision_analyze with image_url: $win ~]\nHi", "Hi", win)
    for (text in listOf("Use @image:$win", "@image:https://example.org/a.jpg", "@image:/tmp/a.txt",
                        "@image:not-a-path.png", "@image:/tmp/example.png and some words")) {
        expect(text, text)
    }
    println("Sent-picture tests passed")
}
