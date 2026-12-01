package io.github.atqamz.handcompanion

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlin.math.abs
import kotlin.math.pow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

private fun fields(s: ColorScheme) =
  listOf(
    s.primary, s.onPrimary, s.primaryContainer, s.onPrimaryContainer, s.inversePrimary,
    s.secondary, s.onSecondary, s.secondaryContainer, s.onSecondaryContainer,
    s.tertiary, s.onTertiary, s.tertiaryContainer, s.onTertiaryContainer,
    s.background, s.onBackground, s.surface, s.onSurface, s.surfaceVariant, s.onSurfaceVariant,
    s.surfaceTint, s.inverseSurface, s.inverseOnSurface,
    s.error, s.onError, s.errorContainer, s.onErrorContainer,
    s.outline, s.outlineVariant, s.scrim,
    s.surfaceBright, s.surfaceDim, s.surfaceContainerLowest, s.surfaceContainerLow,
    s.surfaceContainer, s.surfaceContainerHigh, s.surfaceContainerHighest,
    s.primaryFixed, s.primaryFixedDim, s.onPrimaryFixed, s.onPrimaryFixedVariant,
    s.secondaryFixed, s.secondaryFixedDim, s.onSecondaryFixed, s.onSecondaryFixedVariant,
    s.tertiaryFixed, s.tertiaryFixedDim, s.onTertiaryFixed, s.onTertiaryFixedVariant
  )

private fun luminance(c: Color): Double {
  val argb = c.toArgb()
  val r = ((argb shr 16) and 0xFF) / 255.0
  val g = ((argb shr 8) and 0xFF) / 255.0
  val b = (argb and 0xFF) / 255.0
  return 0.2126729 * r.pow(2.4) + 0.7151522 * g.pow(2.4) + 0.072175 * b.pow(2.4)
}

private fun wcagLuminance(c: Color): Double {
  fun channel(v: Int): Double {
    val s = v / 255.0
    return if (s <= 0.04045) s / 12.92 else ((s + 0.055) / 1.055).pow(2.4)
  }
  val argb = c.toArgb()
  return 0.2126 * channel((argb shr 16) and 0xFF) +
    0.7152 * channel((argb shr 8) and 0xFF) +
    0.0722 * channel(argb and 0xFF)
}

private fun wcagRatio(a: Color, b: Color): Double {
  val la = wcagLuminance(a)
  val lb = wcagLuminance(b)
  return (maxOf(la, lb) + 0.05) / (minOf(la, lb) + 0.05)
}

private fun soften(y: Double) = if (y > 0.022) y else y + (0.022 - y).pow(1.414)

private fun apcaLc(text: Color, ground: Color): Double {
  val yt = soften(luminance(text))
  val yb = soften(luminance(ground))
  if (abs(yb - yt) < 0.0005) return 0.0
  if (yb > yt) {
    val s = (yb.pow(0.56) - yt.pow(0.57)) * 1.14
    return if (s >= 0.1) (s - 0.027) * 100 else 0.0
  }
  val s = (yb.pow(0.65) - yt.pow(0.62)) * 1.14
  return if (s <= -0.1) (s + 0.027) * 100 else 0.0
}

class HandThemeTest {
  @Test
  fun apcaKnownAnswers() {
    assertEquals(106.04, apcaLc(Color.Black, Color.White), 0.01)
    assertEquals(-107.88, apcaLc(Color.White, Color.Black), 0.01)
  }

  @Test
  fun darkSecondaryTextReachesApcaLc60() {
    val hand = DarkHand
    val texts =
      mapOf(
        "muted" to (hand.muted to hand.fill(Tone.Neutral)),
        "neutral" to (hand.ink(Tone.Neutral) to hand.fill(Tone.Neutral)),
        "accent" to (hand.ink(Tone.Accent) to hand.fill(Tone.Accent)),
        "fail" to (hand.ink(Tone.Fail) to hand.fill(Tone.Fail))
      )
    for ((name, text) in texts) {
      val grounds =
        mapOf(
          "bg" to hand.bg,
          "panel" to hand.panel,
          "neutral fill" to hand.fill(Tone.Neutral),
          "own chip" to text.second
        )
      for ((groundName, ground) in grounds) {
        val lc = abs(apcaLc(text.first, ground))
        assertTrue("$name on $groundName: Lc $lc", lc >= 60.0)
      }
    }
  }

  private fun lightSchemeExpected(): List<Color> {
    val t = HandTokensLight
    return listOf(
      t.primary, t.onPrimary, t.neutralBg, t.fg, t.bg,
      t.muted, t.bg, t.line, t.fg,
      t.accent, t.bg, t.accentBg, t.accent,
      t.bg, t.fg, t.bg, t.fg, t.panel, t.muted,
      t.primary, t.fg, t.bg,
      t.fail, t.bg, t.failBg, t.fail,
      t.lineStrong, t.line, Color.Black,
      t.bg, t.panel, t.bg, t.bg,
      t.panel, t.panel, t.panel,
      t.neutralBg, t.line, t.fg, t.muted,
      t.panel, t.line, t.fg, t.muted,
      t.accentBg, t.line, t.accent, t.accent
    )
  }

  private fun darkSchemeExpected(): List<Color> {
    val t = HandTokensDark
    return listOf(
      t.primary, t.onPrimary, t.neutralBg, t.fg, t.bg,
      t.muted, t.bg, t.line, t.fg,
      t.accent, t.bg, t.accentBg, t.accent,
      t.bg, t.fg, t.bg, t.fg, t.panel, t.muted,
      t.primary, t.fg, t.bg,
      t.fail, t.bg, t.failBg, t.fail,
      t.lineStrong, t.line, Color.Black,
      t.bg, t.panel, t.bg, t.bg,
      t.panel, t.panel, t.panel,
      t.neutralBg, t.line, t.fg, t.muted,
      t.panel, t.line, t.fg, t.muted,
      t.accentBg, t.line, t.accent, t.accent
    )
  }

  @Test
  fun everyLightSchemeFieldIsAHandToken() {
    assertEquals(lightSchemeExpected(), fields(scheme(LightHand, lightColorScheme())))
  }

  @Test
  fun everyDarkSchemeFieldIsAHandToken() {
    assertEquals(darkSchemeExpected(), fields(scheme(DarkHand, darkColorScheme())))
  }

  @Test
  fun lightHandIsTheGeneratedTokens() {
    val t = HandTokensLight
    val hand = LightHand
    assertEquals(
      listOf(t.bg, t.fg, t.panel, t.card, t.muted, t.line, t.lineStrong, t.primary, t.onPrimary),
      listOf(hand.bg, hand.fg, hand.panel, hand.card, hand.muted, hand.line, hand.lineStrong, hand.primary, hand.onPrimary)
    )
    assertEquals(listOf(t.screen, t.screenFg), listOf(hand.screen, hand.screenFg))
    assertEquals(
      listOf(t.fail, t.wait, t.pass, t.accent, t.neutral),
      listOf(Tone.Fail, Tone.Wait, Tone.Pass, Tone.Accent, Tone.Neutral).map(hand::ink)
    )
    assertEquals(
      listOf(t.failBg, t.waitBg, t.passBg, t.accentBg, t.neutralBg),
      listOf(Tone.Fail, Tone.Wait, Tone.Pass, Tone.Accent, Tone.Neutral).map(hand::fill)
    )
    assertEquals(t.tints, hand.tints)
  }

  @Test
  fun darkHandIsTheGeneratedTokens() {
    val t = HandTokensDark
    val hand = DarkHand
    assertEquals(
      listOf(t.bg, t.fg, t.panel, t.card, t.muted, t.line, t.lineStrong, t.primary, t.onPrimary),
      listOf(hand.bg, hand.fg, hand.panel, hand.card, hand.muted, hand.line, hand.lineStrong, hand.primary, hand.onPrimary)
    )
    assertEquals(listOf(t.screen, t.screenFg), listOf(hand.screen, hand.screenFg))
    assertEquals(
      listOf(t.fail, t.wait, t.pass, t.accent, t.neutral),
      listOf(Tone.Fail, Tone.Wait, Tone.Pass, Tone.Accent, Tone.Neutral).map(hand::ink)
    )
    assertEquals(
      listOf(t.failBg, t.waitBg, t.passBg, t.accentBg, t.neutralBg),
      listOf(Tone.Fail, Tone.Wait, Tone.Pass, Tone.Accent, Tone.Neutral).map(hand::fill)
    )
    assertEquals(t.tints, hand.tints)
  }

  @Test
  fun shapesAndTypeAreTheGeneratedTokens() {
    assertEquals(
      listOf(HandTokenShapes.radiusXS, HandTokenShapes.radiusSM, HandTokenShapes.radiusMD, HandTokenShapes.radiusLG).map { RoundedCornerShape(it.dp) },
      listOf(HandShapes.extraSmall, HandShapes.small, HandShapes.medium, HandShapes.large)
    )
    assertEquals(HandTokenType.displaySize.sp, HandType.headlineMedium.fontSize)
    assertEquals(HandTokenType.displayLine.sp, HandType.headlineMedium.lineHeight)
    assertEquals(HandTokenType.headingSize.sp, HandType.headlineSmall.fontSize)
    assertEquals(HandTokenType.headingLine.sp, HandType.headlineSmall.lineHeight)
    assertEquals(HandTokenType.titleSize.sp, HandType.titleMedium.fontSize)
    assertEquals(HandTokenType.titleLine.sp, HandType.titleMedium.lineHeight)
    assertEquals(HandTokenType.messageSize.sp, HandType.bodyLarge.fontSize)
    assertEquals(HandTokenType.messageLine.sp, HandType.bodyLarge.lineHeight)
    assertEquals(HandTokenType.bodySize.sp, HandType.bodyMedium.fontSize)
    assertEquals(HandTokenType.bodyLine.sp, HandType.bodyMedium.lineHeight)
    assertEquals(HandTokenType.metaSize.sp, HandType.bodySmall.fontSize)
    assertEquals(HandTokenType.metaLine.sp, HandType.bodySmall.lineHeight)
    assertEquals(HandTokenType.metaSize.sp, HandMono.fontSize)
  }

  @Test
  fun colourPairsKeepWcagContrast() {
    for ((theme, hand) in listOf("light" to LightHand, "dark" to DarkHand)) {
      val inks = Tone.values().map { it.name to hand.ink(it) } + listOf("fg" to hand.fg, "muted" to hand.muted)
      val grounds = listOf("bg" to hand.bg, "panel" to hand.panel, "card" to hand.card)
      val pairs = mutableListOf<Triple<String, Pair<Color, Color>, Double>>()
      for ((ink, c) in inks) for ((ground, g) in grounds) pairs += Triple("$ink/$ground", c to g, 4.5)
      for (tone in Tone.values()) pairs += Triple("${tone.name}/own fill", hand.ink(tone) to hand.fill(tone), 4.5)
      for (tone in Tone.values()) {
        pairs += Triple("fg/${tone.name} fill", hand.fg to hand.fill(tone), 4.5)
        pairs += Triple("muted/${tone.name} fill", hand.muted to hand.fill(tone), 4.5)
      }
      pairs += Triple("screenFg/screen", hand.screenFg to hand.screen, 4.5)
      pairs += Triple("onPrimary/primary", hand.onPrimary to hand.primary, 4.5)
      for ((ground, g) in grounds) pairs += Triple("lineStrong/$ground", hand.lineStrong to g, 3.0)
      for ((name, p, min) in pairs) {
        val ratio = wcagRatio(p.first, p.second)
        assertTrue("$theme $name: ratio $ratio, want at least $min", ratio >= min)
      }
    }
  }
}
