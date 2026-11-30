package io.github.atqamz.handcompanion

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Surface
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp

enum class Tone {
  Fail,
  Wait,
  Pass,
  Accent,
  Neutral
}

class HandColors(
  val bg: Color,
  val fg: Color,
  val panel: Color,
  val card: Color,
  val muted: Color,
  val line: Color,
  val lineStrong: Color,
  val primary: Color,
  val onPrimary: Color,
  val screen: Color,
  val screenFg: Color,
  val tints: List<Color>,
  private val ink: Map<Tone, Color>,
  private val fill: Map<Tone, Color>
) {
  fun ink(tone: Tone) = ink.getValue(tone)

  fun fill(tone: Tone) = fill.getValue(tone)
}

val LightHand =
  HandTokensLight.run {
    HandColors(
      bg = bg,
      fg = fg,
      panel = panel,
      card = card,
      muted = muted,
      line = line,
      lineStrong = lineStrong,
      primary = primary,
      onPrimary = onPrimary,
      screen = screen,
      screenFg = screenFg,
      tints = tints,
      ink =
        mapOf(
          Tone.Fail to fail,
          Tone.Wait to wait,
          Tone.Pass to pass,
          Tone.Neutral to neutral,
          Tone.Accent to accent
        ),
      fill =
        mapOf(
          Tone.Fail to failBg,
          Tone.Wait to waitBg,
          Tone.Pass to passBg,
          Tone.Neutral to neutralBg,
          Tone.Accent to accentBg
        )
    )
  }

val DarkHand =
  HandTokensDark.run {
    HandColors(
      bg = bg,
      fg = fg,
      panel = panel,
      card = card,
      muted = muted,
      line = line,
      lineStrong = lineStrong,
      primary = primary,
      onPrimary = onPrimary,
      screen = screen,
      screenFg = screenFg,
      tints = tints,
      ink =
        mapOf(
          Tone.Fail to fail,
          Tone.Wait to wait,
          Tone.Pass to pass,
          Tone.Neutral to neutral,
          Tone.Accent to accent
        ),
      fill =
        mapOf(
          Tone.Fail to failBg,
          Tone.Wait to waitBg,
          Tone.Pass to passBg,
          Tone.Neutral to neutralBg,
          Tone.Accent to accentBg
        )
    )
  }

val LocalHand = staticCompositionLocalOf { LightHand }

fun tint(fleet: String): Int {
  var hash = 0x811C9DC5.toInt()
  for (byte in fleet.toByteArray()) hash = (hash xor (byte.toInt() and 0xFF)) * 0x01000193
  return (hash.toUInt() % 12u).toInt()
}

internal fun scheme(hand: HandColors, base: ColorScheme): ColorScheme {
  val accent = hand.ink(Tone.Accent)
  val accentFill = hand.fill(Tone.Accent)
  val neutralFill = hand.fill(Tone.Neutral)
  return base.copy(
    primary = hand.primary,
    onPrimary = hand.onPrimary,
    primaryContainer = neutralFill,
    onPrimaryContainer = hand.fg,
    inversePrimary = hand.bg,
    secondary = hand.muted,
    onSecondary = hand.bg,
    secondaryContainer = hand.line,
    onSecondaryContainer = hand.fg,
    tertiary = accent,
    onTertiary = hand.bg,
    tertiaryContainer = accentFill,
    onTertiaryContainer = accent,
    background = hand.bg,
    onBackground = hand.fg,
    surface = hand.bg,
    onSurface = hand.fg,
    surfaceVariant = hand.panel,
    onSurfaceVariant = hand.muted,
    surfaceTint = hand.primary,
    inverseSurface = hand.fg,
    inverseOnSurface = hand.bg,
    error = hand.ink(Tone.Fail),
    onError = hand.bg,
    errorContainer = hand.fill(Tone.Fail),
    onErrorContainer = hand.ink(Tone.Fail),
    outline = hand.lineStrong,
    outlineVariant = hand.line,
    scrim = Color.Black,
    surfaceBright = hand.bg,
    surfaceDim = hand.panel,
    surfaceContainerLowest = hand.bg,
    surfaceContainerLow = hand.bg,
    surfaceContainer = hand.panel,
    surfaceContainerHigh = hand.panel,
    surfaceContainerHighest = hand.panel,
    primaryFixed = neutralFill,
    primaryFixedDim = hand.line,
    onPrimaryFixed = hand.fg,
    onPrimaryFixedVariant = hand.muted,
    secondaryFixed = hand.panel,
    secondaryFixedDim = hand.line,
    onSecondaryFixed = hand.fg,
    onSecondaryFixedVariant = hand.muted,
    tertiaryFixed = accentFill,
    tertiaryFixedDim = hand.line,
    onTertiaryFixed = accent,
    onTertiaryFixedVariant = accent
  )
}

private fun style(
  size: Int,
  line: Int,
  weight: FontWeight,
  spacing: Float = 0f,
  features: String? = null
) =
  TextStyle(
    fontSize = size.sp,
    lineHeight = line.sp,
    fontWeight = weight,
    letterSpacing = spacing.em,
    fontFeatureSettings = features
  )

val HandType =
  Typography(
    headlineMedium =
      style(HandTokenType.displaySize, HandTokenType.displayLine, FontWeight.SemiBold, -0.01f),
    headlineSmall =
      style(HandTokenType.headingSize, HandTokenType.headingLine, FontWeight.SemiBold, -0.01f),
    titleMedium = style(HandTokenType.titleSize, HandTokenType.titleLine, FontWeight.SemiBold),
    bodyLarge = style(HandTokenType.messageSize, HandTokenType.messageLine, FontWeight.Normal),
    bodyMedium = style(HandTokenType.bodySize, HandTokenType.bodyLine, FontWeight.Normal),
    labelLarge = style(HandTokenType.bodySize, HandTokenType.bodyLine, FontWeight.SemiBold),
    labelMedium =
      style(HandTokenType.metaSize, HandTokenType.metaLine, FontWeight.SemiBold, features = "tnum"),
    bodySmall =
      style(HandTokenType.metaSize, HandTokenType.metaLine, FontWeight.Normal, features = "tnum")
  )

val HandMono =
  style(HandTokenType.metaSize, HandTokenType.metaLine, FontWeight.Normal, features = "tnum")
    .copy(fontFamily = FontFamily.Monospace)

val HandShapes =
  Shapes(
    extraSmall = RoundedCornerShape(HandTokenShapes.radiusXS.dp),
    small = RoundedCornerShape(HandTokenShapes.radiusSM.dp),
    medium = RoundedCornerShape(HandTokenShapes.radiusMD.dp),
    large = RoundedCornerShape(HandTokenShapes.radiusLG.dp)
  )

@Composable
fun HandTheme(dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
  val hand = if (dark) DarkHand else LightHand
  CompositionLocalProvider(LocalHand provides hand) {
    MaterialTheme(
      colorScheme = scheme(hand, if (dark) darkColorScheme() else lightColorScheme()),
      typography = HandType,
      shapes = HandShapes
    ) {
      Surface(color = hand.bg, content = content)
    }
  }
}
