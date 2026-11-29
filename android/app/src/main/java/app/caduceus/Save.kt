package app.caduceus

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import android.webkit.MimeTypeMap
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.Icon
import androidx.compose.material3.Slider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.produceState
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

// Getting things out of a chat: a picture, an audio clip, a chart, a file Hermes made.
//
// What a chat shows is kept in the app's own folder, where no other app and no file manager can
// reach it. Saving copies it to where the user looks for such things: pictures to the gallery,
// videos to the movies, sound to the music, everything else to the downloads. Sharing hands it to another app.

/** A file Hermes made on the PC that the chat does not show, but which can be fetched and saved. */
data class RemoteFile(val name: String, val path: String)

/** Saves a file from the chat on the phone. Set by the chat screen, used by everything inside it. */
val LocalSaver = staticCompositionLocalOf<(File) -> Unit> { {} }

object Keep {
    private val BY_ENDING = mapOf(
        "mp3" to "audio/mpeg", "ogg" to "audio/ogg", "opus" to "audio/ogg", "wav" to "audio/x-wav", "m4a" to "audio/mp4",
        "aac" to "audio/aac", "flac" to "audio/flac", "html" to "text/html", "htm" to "text/html", "svg" to "image/svg+xml",
"mp4" to "video/mp4", "m4v" to "video/mp4", "webm" to "video/webm", "mkv" to "video/x-matroska", "mov" to "video/quicktime", "3gp" to "video/3gpp",
        "md" to "text/markdown", "txt" to "text/plain", "csv" to "text/csv", "json" to "application/json", "pdf" to "application/pdf",
    )
    private val ENDING_OF = mapOf("image/png" to "png", "image/jpeg" to "jpg", "image/gif" to "gif", "image/webp" to "webp", "image/bmp" to "bmp")

    /**
     * What kind of file this is. A picture is recognised by its first bytes, because a picture
     * fetched from the web is kept without an ending to its name.
     */
    fun kind(file: File): String {
        val head = ByteArray(12)
        val n = runCatching { file.inputStream().use { it.read(head) } }.getOrDefault(0)
        fun at(i: Int) = if (i < n) head[i].toInt() and 0xFF else -1
        when {
            at(0) == 0x89 && at(1) == 0x50 && at(2) == 0x4E && at(3) == 0x47 -> return "image/png"
            at(0) == 0xFF && at(1) == 0xD8 -> return "image/jpeg"
            at(0) == 0x47 && at(1) == 0x49 && at(2) == 0x46 -> return "image/gif"
            at(0) == 0x52 && at(1) == 0x49 && at(2) == 0x46 && at(3) == 0x46 && at(8) == 0x57 && at(9) == 0x45 && at(10) == 0x42 && at(11) == 0x50 -> return "image/webp"
            at(0) == 0x42 && at(1) == 0x4D && file.name.endsWith(".bmp", ignoreCase = true) -> return "image/bmp"
        }
        val ending = file.name.substringAfterLast('.', "").lowercase()
        return BY_ENDING[ending] ?: MimeTypeMap.getSingleton().getMimeTypeFromExtension(ending) ?: "application/octet-stream"
    }

    /**
     * The name to save a file under. The app keeps a file as "number-name", with the name it had
     * on the PC; that name comes back. A picture from the web has no name, so it gets the date.
     */
    fun name(file: File): String {
        val own = file.name.substringAfter('-', file.name)
        if (own != "web" && own.contains('.')) return own.replace(Regex("[\\\\/:*?\"<>|]"), "_")
        val ending = ENDING_OF[kind(file)] ?: "bin"
        return "caduceus-" + SimpleDateFormat("yyyyMMdd-HHmmss", Locale.ROOT).format(Date()) + "." + ending
    }

    /**
     * Copies a file to the phone's shared storage and returns the folder it went to. Android 10 and
     * later let an app add files there without asking for access to everything else in it.
     */
    @androidx.annotation.RequiresApi(29)
    fun toShared(context: Context, file: File): String {
        val kind = kind(file)
        val (collection, folder) = when {
            kind.startsWith("image/") && kind != "image/svg+xml" ->
                MediaStore.Images.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY) to Environment.DIRECTORY_PICTURES
            kind.startsWith("video/") ->
                MediaStore.Video.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY) to Environment.DIRECTORY_MOVIES
            kind.startsWith("audio/") ->
                MediaStore.Audio.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY) to Environment.DIRECTORY_MUSIC
            else -> MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY) to Environment.DIRECTORY_DOWNLOADS
        }
        val where = "$folder/Caduceus"
        val resolver = context.contentResolver
        val entry = ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, name(file))
            put(MediaStore.MediaColumns.MIME_TYPE, kind)
            put(MediaStore.MediaColumns.RELATIVE_PATH, where)
            put(MediaStore.MediaColumns.IS_PENDING, 1) // hidden from other apps until it is whole
        }
        val uri = resolver.insert(collection, entry) ?: throw java.io.IOException("the phone refused the file")
        try {
            write(context, uri, file)
            resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null)
        } catch (e: Exception) {
            runCatching { resolver.delete(uri, null, null) }
            throw e
        }
        return where
    }

    fun write(context: Context, uri: Uri, file: File) {
        val out = context.contentResolver.openOutputStream(uri) ?: throw java.io.IOException("the place could not be opened")
        out.use { o -> file.inputStream().use { it.copyTo(o) } }
    }

    /** Hands a file to another app: a messenger, the mail, a cloud drive. */
    fun share(context: Context, file: File) {
        runCatching {
            // Other apps see the name of what they are given, so it is given under its proper name.
            val dir = File(context.cacheDir, "share").apply { mkdirs() }
            dir.listFiles()?.forEach { it.delete() }
            val copy = File(dir, name(file))
            file.copyTo(copy, overwrite = true)
            val uri = FileProvider.getUriForFile(context, context.packageName + ".files", copy)
            val send = Intent(Intent.ACTION_SEND).setType(kind(file)).putExtra(Intent.EXTRA_STREAM, uri)
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
            send.clipData = android.content.ClipData.newRawUri("", uri)
            context.startActivity(Intent.createChooser(send, null))
        }.onFailure { Toast.makeText(context, tr("Not saved: %s", it.message), Toast.LENGTH_LONG).show() }
    }
}

/**
 * Gives the function that saves a file from the chat. On Android 10 and later the file goes
 * straight to the gallery, the music or the downloads. Older Android lets an app write there only
 * with access to all the user's files, so there the user picks the place instead.
 */
@Composable
fun rememberSaver(): (File) -> Unit {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var waiting by rememberSaveable { mutableStateOf("") }
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("*/*")) { uri ->
        val file = File(waiting)
        waiting = ""
        if (uri != null && file.isFile) {
            scope.launch {
                val done = withContext(Dispatchers.IO) { runCatching { Keep.write(context, uri, file) } }
                Toast.makeText(context, done.fold({ tr("Saved") }, { tr("Not saved: %s", it.message) }), Toast.LENGTH_LONG).show()
            }
        }
    }
    return remember(context) {
        { file: File ->
            if (Build.VERSION.SDK_INT >= 29) {
                scope.launch {
                    val done = withContext(Dispatchers.IO) { runCatching { Keep.toShared(context, file) } }
                    Toast.makeText(context, done.fold({ tr("Saved to %s", it) }, { tr("Not saved: %s", it.message) }), Toast.LENGTH_LONG).show()
                }
            } else {
                waiting = file.absolutePath
                runCatching { pick.launch(Keep.name(file)) }
                    .onFailure { Toast.makeText(context, tr("Not saved: %s", it.message), Toast.LENGTH_LONG).show() }
            }
            Unit
        }
    }
}

/**
 * A picture on the whole screen. Two fingers zoom and move it, a double tap zooms in on the place
 * tapped and back out. The picture can be saved to the phone or handed to another app.
 */
@Composable
fun PictureViewer(file: File, onClose: () -> Unit) {
    val context = LocalContext.current
    val save = LocalSaver.current
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        var scale by remember { mutableStateOf(1f) }
        var offset by remember { mutableStateOf(Offset.Zero) }
        var box by remember { mutableStateOf(IntSize.Zero) }

        // Zooms by [zoom] so that the place under the fingers stays under them, and moves by [pan].
        // The picture cannot be pushed off the screen.
        fun move(fingers: Offset, pan: Offset, zoom: Float) {
            val next = (scale * zoom).coerceIn(1f, 8f)
            val by = next / scale
            val centre = Offset(box.width / 2f, box.height / 2f)
            val to = (fingers - centre) * (1 - by) + offset * by + pan
            val farX = box.width * (next - 1) / 2
            val farY = box.height * (next - 1) / 2
            scale = next
            offset = Offset(to.x.coerceIn(-farX, farX), to.y.coerceIn(-farY, farY))
        }

        Box(
            Modifier.fillMaxSize().background(Color.Black).onSizeChanged { box = it }
                .pointerInput(Unit) {
                    detectTapGestures(onDoubleTap = { at ->
                        if (scale > 1.05f) {
                            scale = 1f
                            offset = Offset.Zero
                        } else {
                            move(at, Offset.Zero, 2.5f)
                        }
                    })
                }
                .pointerInput(Unit) { detectTransformGestures { fingers, pan, zoom, _ -> move(fingers, pan, zoom) } },
        ) {
            val bitmap = rememberPicture(file, maxSide = 2400)
            if (bitmap == null) {
                CircularProgressIndicator(Modifier.align(Alignment.Center))
            } else {
                Image(
                    bitmap, null, contentScale = ContentScale.Fit,
                    modifier = Modifier.fillMaxSize().graphicsLayer {
                        scaleX = scale
                        scaleY = scale
                        translationX = offset.x
                        translationY = offset.y
                    },
                )
            }
            Row(
                Modifier.align(Alignment.TopCenter).fillMaxWidth().background(Color(0x88000000)).statusBarsPadding().padding(horizontal = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onClose) { Text(tr("Close"), color = Color.White) }
                Spacer(Modifier.weight(1f))
                TextButton(onClick = { Keep.share(context, file) }) { Text(tr("Share"), color = Color.White) }
                TextButton(onClick = { save(file) }) { Text(tr("Save"), color = Color.White) }
            }
        }
    }
}

/** The first picture of a video, to show in the chat before it is played. */
@Composable
private fun rememberVideoFrame(file: File): ImageBitmap? = produceState<ImageBitmap?>(null, file, file.length(), file.lastModified()) {
    value = withContext(Dispatchers.IO) {
        runCatching {
            val reader = android.media.MediaMetadataRetriever()
            try {
                reader.setDataSource(file.absolutePath)
                reader.getFrameAtTime(0)?.asImageBitmap()
            } finally {
                reader.release()
            }
        }.getOrNull()
    }
}.value

/** A video in the chat: its first picture with a play mark. A tap plays it on the whole screen. */
@Composable
fun VideoCard(file: File) {
    var open by remember { mutableStateOf(false) }
    val save = LocalSaver.current
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Box(
            Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(Color.Black).clickable { open = true },
            contentAlignment = Alignment.Center,
        ) {
            val frame = rememberVideoFrame(file)
            if (frame != null) {
                Image(frame, null, contentScale = ContentScale.FillWidth, modifier = Modifier.fillMaxWidth())
            } else {
                Box(Modifier.fillMaxWidth().height(180.dp))
            }
            Box(Modifier.size(56.dp).clip(CircleShape).background(Color(0x99000000)), contentAlignment = Alignment.Center) {
                Icon(Icons.Filled.PlayArrow, null, tint = Color.White, modifier = Modifier.size(36.dp))
            }
        }
        TextButton(onClick = { save(file) }) { Text(tr("Save")) }
    }
    if (open) VideoViewer(file) { open = false }
}

/**
 * A video on the whole screen. It starts by itself and plays round and round, as short clips are
 * meant to. A tap pauses it and starts it again; the bar at the bottom moves through it.
 */
@Composable
fun VideoViewer(file: File, onClose: () -> Unit) {
    val context = LocalContext.current
    val save = LocalSaver.current
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        var player by remember { mutableStateOf<android.widget.VideoView?>(null) }
        var failed by remember { mutableStateOf(false) }
        var paused by remember { mutableStateOf(false) }
        var length by remember { mutableStateOf(0) }
        var at by remember { mutableStateOf(0) }
        LaunchedEffect(player) {
            while (true) {
                player?.let { if (length > 0 && !paused) at = runCatching { it.currentPosition }.getOrDefault(at) }
                kotlinx.coroutines.delay(200)
            }
        }
        DisposableEffect(Unit) { onDispose { runCatching { player?.stopPlayback() } } }
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            if (failed) {
                Text(tr("This video cannot be played on the phone."), color = Color.White, modifier = Modifier.align(Alignment.Center).padding(24.dp))
            } else {
                AndroidView(
                    factory = { c ->
                        android.widget.VideoView(c).apply {
                            layoutParams = android.view.ViewGroup.LayoutParams(android.view.ViewGroup.LayoutParams.MATCH_PARENT, android.view.ViewGroup.LayoutParams.MATCH_PARENT)
                            setOnPreparedListener { p ->
                                p.isLooping = true
                                length = duration
                                start()
                            }
                            setOnErrorListener { _, _, _ ->
                                failed = true
                                true
                            }
                            setVideoPath(file.absolutePath)
                            player = this
                        }
                    },
                    modifier = Modifier.align(Alignment.Center),
                )
                // Over the video, so that a tap anywhere pauses it: the video itself takes no taps.
                Box(
                    Modifier.fillMaxSize().clickable(interactionSource = remember { MutableInteractionSource() }, indication = null) {
                        player?.let {
                            if (paused) it.start() else it.pause()
                            paused = !paused
                        }
                    },
                    contentAlignment = Alignment.Center,
                ) {
                    if (paused) {
                        Box(Modifier.size(72.dp).clip(CircleShape).background(Color(0x99000000)), contentAlignment = Alignment.Center) {
                            Icon(Icons.Filled.PlayArrow, null, tint = Color.White, modifier = Modifier.size(46.dp))
                        }
                    }
                }
                if (length > 0) {
                    Box(Modifier.align(Alignment.BottomCenter).fillMaxWidth().background(Color(0x88000000)).navigationBarsPadding().padding(horizontal = 16.dp)) {
                        Slider(
                            value = at.toFloat().coerceIn(0f, length.toFloat()),
                            onValueChange = {
                                at = it.toInt()
                                runCatching { player?.seekTo(it.toInt()) }
                            },
                            valueRange = 0f..length.toFloat(),
                        )
                    }
                }
            }
            Row(
                Modifier.align(Alignment.TopCenter).fillMaxWidth().background(Color(0x88000000)).statusBarsPadding().padding(horizontal = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                TextButton(onClick = onClose) { Text(tr("Close"), color = Color.White) }
                Spacer(Modifier.weight(1f))
                TextButton(onClick = { Keep.share(context, file) }) { Text(tr("Share"), color = Color.White) }
                TextButton(onClick = { save(file) }) { Text(tr("Save"), color = Color.White) }
            }
        }
    }
}
