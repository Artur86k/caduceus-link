package app.caduceus

import androidx.compose.animation.core.animate
import androidx.compose.animation.core.tween
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.coerceIn
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

/**
 * The chat with a list beside it that comes in from the left, as in other chat apps: a swipe to
 * the right anywhere on the chat pulls the list out as far as the finger goes, and a swipe to the
 * left, or a tap beside the list, puts it away. What already moves sideways inside the chat (a
 * wide table, a line of code) keeps its own swipe.
 *
 * The very edge of the screen is not the app's: with gesture navigation a swipe from there is the
 * phone's "back", which the chat answers by opening the list as well.
 */
@Composable
fun SideDrawer(
    open: Boolean,
    onOpen: () -> Unit,
    onClose: () -> Unit,
    onShowing: () -> Unit, // the list starts to come out: the moment to bring it up to date
    drawer: @Composable () -> Unit,
    content: @Composable () -> Unit,
) {
    var shown by remember { mutableFloatStateOf(if (open) 1f else 0f) } // how much of the list is out
    var dragging by remember { mutableStateOf(false) }
    val visible by remember { derivedStateOf { shown > 0f } }
    val wellOut by remember { derivedStateOf { shown > 0.2f } }
    val close by rememberUpdatedState(onClose)
    val showing by rememberUpdatedState(onShowing)

    // Let go of, the list goes all the way to where it belongs.
    LaunchedEffect(open, dragging) {
        if (!dragging) animate(shown, if (open) 1f else 0f, animationSpec = tween(220)) { v, _ -> shown = v }
    }
    LaunchedEffect(visible || open) { if (visible || open) showing() }
    // The keyboard belongs to the side that is in front.
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    LaunchedEffect(wellOut) {
        focus.clearFocus()
        keyboard?.hide()
    }

    BoxWithConstraints(Modifier.fillMaxSize()) {
        val panel = (maxWidth - 56.dp).coerceIn(240.dp, 420.dp)
        val density = LocalDensity.current
        val panelPx = with(density) { panel.toPx() }
        val fling = with(density) { 400.dp.toPx() } // a quick flick decides, wherever the list stands
        Box(
            Modifier.fillMaxSize().draggable(
                orientation = Orientation.Horizontal,
                state = rememberDraggableState { moved -> shown = (shown + moved / panelPx).coerceIn(0f, 1f) },
                onDragStarted = { dragging = true },
                onDragStopped = { speed ->
                    val out = if (speed > fling) true else if (speed < -fling) false else shown > 0.5f
                    dragging = false
                    if (out != open) {
                        if (out) onOpen() else onClose()
                    }
                },
            ),
        ) {
            content()
            if (visible || open) {
                // The chat darkens under the list. A tap there puts the list away; a swipe is left to the drawer.
                Box(
                    Modifier.fillMaxSize().drawBehind { drawRect(Color.Black.copy(alpha = 0.5f * shown)) }
                        .pointerInput(Unit) {
                            awaitEachGesture {
                                awaitFirstDown(requireUnconsumed = false)
                                if (waitForUpOrCancellation() != null) close()
                            }
                        },
                )
                Box(
                    Modifier.width(panel).fillMaxHeight()
                        .offset { IntOffset((-panelPx * (1f - shown)).roundToInt(), 0) }
                        .shadow(8.dp)
                        .pointerInput(Unit) {}, // a tap on an empty place of the list is not a tap beside it
                ) { drawer() }
            }
        }
    }
}
