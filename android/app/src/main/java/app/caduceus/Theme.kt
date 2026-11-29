package app.caduceus

import android.app.Activity
import android.content.Context
import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.core.view.WindowCompat

/** The look the user chose: light or dark, and the colour everything is tinted with. */
object ThemeState {
    /** "system", "light" or "dark". */
    var mode by mutableStateOf("system")
        private set

    /** One of the names in [COLORS]. */
    var color by mutableStateOf("device")
        private set

    /** Name, label and the colour itself. "device" takes the colours of the phone's wallpaper, on Android 12 and later. */
    val COLORS = listOf(
        Triple("device", "Phone colours", Color(0xFF7A8A99)),
        Triple("teal", "Teal", Color(0xFF0F6B66)),
        Triple("blue", "Blue", Color(0xFF1E5FBF)),
        Triple("violet", "Violet", Color(0xFF6B4FC4)),
        Triple("rose", "Rose", Color(0xFFC2416C)),
        Triple("amber", "Amber", Color(0xFFB36A00)),
        Triple("green", "Green", Color(0xFF2E7D32)),
        Triple("graphite", "Graphite", Color(0xFF5B6770)),
    )

    val deviceColorsAvailable get() = Build.VERSION.SDK_INT >= 31

    private fun prefs(context: Context) = context.getSharedPreferences("settings", Context.MODE_PRIVATE)

    fun load(context: Context) {
        mode = prefs(context).getString("theme_mode", "system") ?: "system"
        color = prefs(context).getString("theme_color", if (deviceColorsAvailable) "device" else "teal") ?: "teal"
        if (color == "device" && !deviceColorsAvailable) color = "teal"
    }

    fun chooseMode(context: Context, value: String) {
        mode = value
        prefs(context).edit().putString("theme_mode", value).apply()
    }

    fun chooseColor(context: Context, value: String) {
        color = value
        prefs(context).edit().putString("theme_color", value).apply()
    }
}

/** Builds a full set of colours from one accent: calm neutral surfaces with a slight tint of it. */
fun schemeFrom(accent: Color, dark: Boolean): ColorScheme {
    val bg = lerp(if (dark) Color(0xFF0F1315) else Color(0xFFF8FAFB), accent, if (dark) 0.035f else 0.02f)
    val ink = if (dark) Color(0xFFE4E9EB) else Color(0xFF161B1E)
    fun surface(t: Float) = lerp(lerp(bg, ink, t), accent, 0.03f)
    val primary = if (dark) lerp(accent, Color.White, 0.42f) else lerp(accent, Color.Black, 0.12f)
    val onPrimary = if (dark) lerp(accent, Color.Black, 0.72f) else Color.White
    val container = lerp(bg, accent, if (dark) 0.34f else 0.20f)
    val onContainer = if (dark) lerp(accent, Color.White, 0.82f) else lerp(accent, Color.Black, 0.62f)
    val base = if (dark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = primary, onPrimary = onPrimary, primaryContainer = container, onPrimaryContainer = onContainer,
        inversePrimary = if (dark) lerp(accent, Color.Black, 0.12f) else lerp(accent, Color.White, 0.42f),
        secondary = lerp(primary, ink, 0.35f), onSecondary = onPrimary,
        secondaryContainer = lerp(bg, accent, if (dark) 0.20f else 0.11f), onSecondaryContainer = ink,
        tertiary = lerp(primary, ink, 0.2f), onTertiary = onPrimary,
        tertiaryContainer = lerp(bg, accent, if (dark) 0.27f else 0.15f), onTertiaryContainer = ink,
        background = bg, onBackground = ink, surface = bg, onSurface = ink,
        surfaceVariant = surface(0.09f), onSurfaceVariant = lerp(ink, bg, 0.32f),
        surfaceTint = primary,
        surfaceBright = surface(if (dark) 0.14f else 0f), surfaceDim = surface(if (dark) 0f else 0.10f),
        surfaceContainerLowest = surface(if (dark) 0f else 0.0f).let { if (dark) lerp(it, Color.Black, 0.25f) else lerp(it, Color.White, 0.6f) },
        surfaceContainerLow = surface(0.03f), surfaceContainer = surface(0.05f),
        surfaceContainerHigh = surface(0.08f), surfaceContainerHighest = surface(0.11f),
        outline = lerp(bg, ink, 0.45f), outlineVariant = lerp(bg, ink, 0.17f),
    )
}

@Composable
fun CaduceusTheme(content: @Composable () -> Unit) {
    val dark = when (ThemeState.mode) {
        "light" -> false
        "dark" -> true
        else -> isSystemInDarkTheme()
    }
    val context = LocalContext.current
    val scheme = if (ThemeState.color == "device" && ThemeState.deviceColorsAvailable) {
        if (dark) dynamicDarkColorScheme(context) else dynamicLightColorScheme(context)
    } else {
        schemeFrom(ThemeState.COLORS.firstOrNull { it.first == ThemeState.color }?.third ?: ThemeState.COLORS[1].third, dark)
    }
    // The clock and battery at the top must stay readable when the app is dark and the phone is light, or the other way round.
    val view = LocalView.current
    SideEffect {
        (view.context as? Activity)?.window?.let { w ->
            val bars = WindowCompat.getInsetsController(w, view)
            bars.isAppearanceLightStatusBars = !dark
            bars.isAppearanceLightNavigationBars = !dark
        }
    }
    MaterialTheme(colorScheme = scheme, content = content)
}
