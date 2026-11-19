package com.veepeeen.app.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

object Pal {
    val bg = Color(0xFF0B0D14)
    val bg2 = Color(0xFF10131C)
    val panel = Color(0xFF141824)
    val panel2 = Color(0xFF191E2C)
    val line = Color(0xFF232A3B)
    val line2 = Color(0xFF2C3449)
    val text = Color(0xFFE7EAF3)
    val muted = Color(0xFF8A93A9)
    val dim = Color(0xFF5D667C)
    val accent = Color(0xFF7C5CFF)
    val accent2 = Color(0xFF22D3EE)
    val green = Color(0xFF22C55E)
    val amber = Color(0xFFF59E0B)
    val red = Color(0xFFEF4444)
}

private val scheme = darkColorScheme(
    primary = Pal.accent,
    onPrimary = Color.White,
    primaryContainer = Color(0xFF2A2350),
    onPrimaryContainer = Pal.text,
    secondary = Pal.accent2,
    onSecondary = Color(0xFF00141A),
    secondaryContainer = Color(0xFF1D2433),
    onSecondaryContainer = Pal.text,
    background = Pal.bg,
    onBackground = Pal.text,
    surface = Pal.bg2,
    onSurface = Pal.text,
    surfaceVariant = Pal.panel2,
    onSurfaceVariant = Pal.muted,
    surfaceContainer = Pal.panel,
    surfaceContainerHigh = Pal.panel2,
    surfaceContainerHighest = Pal.panel2,
    surfaceContainerLow = Pal.bg2,
    surfaceContainerLowest = Pal.bg,
    outline = Pal.line2,
    outlineVariant = Pal.line,
    error = Pal.red,
    onError = Color.White,
)

@Composable
fun VeePeeEnTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = scheme, content = content)
}
