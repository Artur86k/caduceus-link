package app.caduceus

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.ImageFormat
import android.graphics.SurfaceTexture
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CaptureRequest
import android.media.Image
import android.media.ImageReader
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.SystemClock
import android.util.Size
import android.view.Surface
import android.view.TextureView
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader

/** Prefix of a pairing code, as printed by "caduceus agent pair". */
const val PAIR_PREFIX = "cad-pair:"

/**
 * Reads QR codes from the back camera. Frames are examined on the phone and never stored or sent.
 * Uses the platform camera interface directly and the open source ZXing decoder.
 */
class QrCamera(private val context: Context, private val view: TextureView, private val onCode: (String) -> Unit) {
    private val thread = HandlerThread("qr-camera").apply { start() }
    private val handler = Handler(thread.looper)
    private val main = Handler(Looper.getMainLooper())
    private val qr = QRCodeReader()
    private val hints = mapOf(DecodeHintType.TRY_HARDER to true, DecodeHintType.ALSO_INVERTED to true)

    private var device: CameraDevice? = null
    private var session: CameraCaptureSession? = null
    private var reader: ImageReader? = null
    private var lastTry = 0L

    @Volatile
    private var done = false

    fun start() {
        if (view.isAvailable) open()
        view.surfaceTextureListener = object : TextureView.SurfaceTextureListener {
            override fun onSurfaceTextureAvailable(s: SurfaceTexture, w: Int, h: Int) = open()
            override fun onSurfaceTextureSizeChanged(s: SurfaceTexture, w: Int, h: Int) {}
            override fun onSurfaceTextureUpdated(s: SurfaceTexture) {}
            override fun onSurfaceTextureDestroyed(s: SurfaceTexture): Boolean {
                close()
                return true
            }
        }
    }

    @SuppressLint("MissingPermission") // the caller asks for the camera permission before showing this screen
    private fun open() {
        if (device != null || done) return
        try {
            val manager = context.getSystemService(CameraManager::class.java)
            val id = manager.cameraIdList.firstOrNull {
                manager.getCameraCharacteristics(it).get(CameraCharacteristics.LENS_FACING) == CameraCharacteristics.LENS_FACING_BACK
            } ?: manager.cameraIdList.firstOrNull() ?: return
            val sizes = manager.getCameraCharacteristics(id).get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)
                ?.getOutputSizes(ImageFormat.YUV_420_888).orEmpty()
            val size = sizes.filter { it.width * 9 == it.height * 16 && it.width <= 1920 }.maxByOrNull { it.width }
                ?: sizes.firstOrNull { it.width <= 1920 } ?: Size(1280, 720)

            val texture = view.surfaceTexture ?: return
            texture.setDefaultBufferSize(size.width, size.height)
            val preview = Surface(texture)
            val frames = ImageReader.newInstance(size.width, size.height, ImageFormat.YUV_420_888, 2)
            reader = frames
            frames.setOnImageAvailableListener({ r ->
                val image = runCatching { r.acquireLatestImage() }.getOrNull() ?: return@setOnImageAvailableListener
                try {
                    look(image)
                } finally {
                    image.close()
                }
            }, handler)

            manager.openCamera(id, object : CameraDevice.StateCallback() {
                override fun onOpened(camera: CameraDevice) {
                    device = camera
                    val request = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
                        addTarget(preview)
                        addTarget(frames.surface)
                        set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
                    }
                    @Suppress("DEPRECATION")
                    camera.createCaptureSession(listOf(preview, frames.surface), object : CameraCaptureSession.StateCallback() {
                        override fun onConfigured(s: CameraCaptureSession) {
                            session = s
                            runCatching { s.setRepeatingRequest(request.build(), null, handler) }
                        }

                        override fun onConfigureFailed(s: CameraCaptureSession) {}
                    }, handler)
                }

                override fun onDisconnected(camera: CameraDevice) = camera.close()
                override fun onError(camera: CameraDevice, error: Int) = camera.close()
            }, handler)
        } catch (_: Exception) {
            // No usable camera. The pairing screen still accepts the code as text.
        }
    }

    private fun look(image: Image) {
        val now = SystemClock.elapsedRealtime()
        if (done || now - lastTry < 120) return
        lastTry = now
        val plane = image.planes[0]
        val bytes = ByteArray(plane.buffer.remaining())
        plane.buffer.get(bytes)
        val text = try {
            // The brightness plane is all a QR code needs. Rows may be padded, so the row stride is the data width.
            val source = PlanarYUVLuminanceSource(bytes, plane.rowStride, image.height, 0, 0, image.width, image.height, false)
            qr.decode(BinaryBitmap(HybridBinarizer(source)), hints).text
        } catch (_: Exception) {
            null
        } finally {
            qr.reset()
        }
        if (text != null && text.startsWith(PAIR_PREFIX)) {
            done = true
            main.post { onCode(text) }
        }
    }

    fun close() {
        done = true
        runCatching { session?.close() }
        runCatching { device?.close() }
        runCatching { reader?.close() }
        session = null
        device = null
        reader = null
        thread.quitSafely()
    }
}

@Composable
fun ScanScreen(onCode: (String) -> Unit, onBack: () -> Unit) {
    BackHandler(onBack = onBack)
    val deliver by rememberUpdatedState(onCode)
    val camera = remember { mutableStateOf<QrCamera?>(null) }
    DisposableEffect(Unit) { onDispose { camera.value?.close() } }

    Box(Modifier.fillMaxSize().background(Color.Black)) {
        AndroidView(
            factory = { ctx ->
                TextureView(ctx).also { view ->
                    camera.value = QrCamera(ctx, view) { deliver(it) }.also { it.start() }
                }
            },
            // The camera picture is 16:9 on its side, so an upright 9:16 box shows it without distortion.
            modifier = Modifier.align(Alignment.Center).fillMaxWidth().aspectRatio(9f / 16f),
        )
        Text(
            tr("Point the camera at the code on the PC screen"),
            color = Color.White,
            textAlign = TextAlign.Center,
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.align(Alignment.TopCenter).systemBarsPadding().padding(24.dp),
        )
        TextButton(onClick = onBack, modifier = Modifier.align(Alignment.BottomCenter).systemBarsPadding().padding(16.dp)) {
            Text(tr("Cancel"), color = Color.White)
        }
    }
}
