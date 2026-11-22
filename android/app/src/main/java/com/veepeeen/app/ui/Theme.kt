package com.veepeeen.app.ui

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

object Pal {
    val bg = Color(0xFF070910)
    val bg2 = Color(0xFF0C0F18)
    val panel = Color(0xFF121624)
    val panel2 = Color(0xFF181D2E)
    val glass = Color(0x14FFFFFF)
    val line = Color(0x1FFFFFFF)
    val line2 = Color(0x2EFFFFFF)
    val text = Color(0xFFF1F3FA)
    val muted = Color(0xFF98A1B8)
    val dim = Color(0xFF636C84)
    val accent = Color(0xFF7C5CFF)
    val accent2 = Color(0xFF22D3EE)
    val green = Color(0xFF22C55E)
    val greenSoft = Color(0x2622C55E)
    val amber = Color(0xFFF59E0B)
    val amberSoft = Color(0x26F59E0B)
    val red = Color(0xFFEF4444)
    val redSoft = Color(0x26EF4444)

    val accentBrush = Brush.linearGradient(listOf(Color(0xFF7C5CFF), Color(0xFF22D3EE)))
    val bgBrush = Brush.verticalGradient(
        0f to Color(0xFF151036),
        0.35f to Color(0xFF0A0C16),
        1f to Color(0xFF070910),
    )
    val cardBrush = Brush.verticalGradient(listOf(Color(0xFF161B2B), Color(0xFF111522)))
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

private val shapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
    small = RoundedCornerShape(12.dp),
    medium = RoundedCornerShape(16.dp),
    large = RoundedCornerShape(22.dp),
    extraLarge = RoundedCornerShape(28.dp),
)

private val base = Typography()
private val typography = base.copy(
    titleLarge = base.titleLarge.copy(fontWeight = FontWeight.Bold, letterSpacing = (-0.3).sp),
    titleMedium = base.titleMedium.copy(fontWeight = FontWeight.SemiBold),
    labelLarge = base.labelLarge.copy(fontWeight = FontWeight.SemiBold, letterSpacing = 0.2.sp),
)

/** Small uppercase section caption, like the Windows app's "BEST SERVERS". */
val captionStyle = TextStyle(fontSize = 11.sp, fontWeight = FontWeight.SemiBold, letterSpacing = 1.2.sp, color = Pal.dim)

@Composable
fun VeePeeEnTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = scheme, shapes = shapes, typography = typography, content = content)
}
