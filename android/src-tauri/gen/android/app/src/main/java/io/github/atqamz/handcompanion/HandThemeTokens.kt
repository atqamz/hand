// Code generated from docs/tokens.json by `go generate ./internal/desktop/kit`; DO NOT EDIT.

package io.github.atqamz.handcompanion

import androidx.compose.ui.graphics.Color

internal object HandTokensLight {
  val accent = Color(0xFF1D55C4)
  val accentBg = Color(0xFFE5EDFC)
  val bg = Color(0xFFFFFFFF)
  val card = Color(0xFFE6EAED)
  val fail = Color(0xFFC0182B)
  val failBg = Color(0xFFFDE9EB)
  val fg = Color(0xFF14171A)
  val line = Color(0xFFDCE0E4)
  val lineStrong = Color(0xFF6C757E)
  val muted = Color(0xFF535B63)
  val neutral = Color(0xFF535B63)
  val neutralBg = Color(0xFFECEFF1)
  val onPrimary = Color(0xFFFFFFFF)
  val panel = Color(0xFFEEF1F3)
  val pass = Color(0xFF16703A)
  val passBg = Color(0xFFE2F2E7)
  val primary = Color(0xFF14171A)
  val screen = Color(0xFF111417)
  val screenFg = Color(0xFFD6DCE2)
  val wait = Color(0xFF8A5200)
  val waitBg = Color(0xFFFFEFCF)
  val tints =
    listOf(
      Color(0xFF407ACC),
      Color(0xFF736AD7),
      Color(0xFF9F58D3),
      Color(0xFFCA38BE),
      Color(0xFFCE4880),
      Color(0xFFCD4F44),
      Color(0xFFA1702B),
      Color(0xFF777F22),
      Color(0xFF4D8724),
      Color(0xFF258B2D),
      Color(0xFF24895F),
      Color(0xFF25848D)
    )
}

internal object HandTokensDark {
  val accent = Color(0xFF9DBBFF)
  val accentBg = Color(0xFF1A2947)
  val bg = Color(0xFF1A1E22)
  val card = Color(0xFF23292E)
  val fail = Color(0xFFFF9CA0)
  val failBg = Color(0xFF3B1A1E)
  val fg = Color(0xFFE8EBEE)
  val line = Color(0xFF2B3137)
  val lineStrong = Color(0xFF7A848E)
  val muted = Color(0xFFB1B9C1)
  val neutral = Color(0xFFB1B9C1)
  val neutralBg = Color(0xFF23292E)
  val onPrimary = Color(0xFF14171A)
  val panel = Color(0xFF131619)
  val pass = Color(0xFF5FCD89)
  val passBg = Color(0xFF123020)
  val primary = Color(0xFFE8EBEE)
  val screen = Color(0xFF0B0D0F)
  val screenFg = Color(0xFFD6DCE2)
  val wait = Color(0xFFF0B03A)
  val waitBg = Color(0xFF33270E)
  val tints =
    listOf(
      Color(0xFF5B8FE0),
      Color(0xFF8B82EA),
      Color(0xFFB06FE3),
      Color(0xFFD955CC),
      Color(0xFFE0628F),
      Color(0xFFE06A5E),
      Color(0xFFC18A3C),
      Color(0xFF9AA13A),
      Color(0xFF6EA73D),
      Color(0xFF45AD50),
      Color(0xFF3FAC7C),
      Color(0xFF3FA6B0)
    )
}

internal object HandTokenShapes {
  const val radiusLG = 10
  const val radiusMD = 6
  const val radiusSM = 4
  const val radiusXS = 3
}

internal object HandTokenLengths {
  const val rowLG = 48
  const val sheet = 52
  const val space10 = 10
  const val space12 = 12
  const val space14 = 14
  const val space16 = 16
  const val space2 = 2
  const val space20 = 20
  const val space24 = 24
  const val space4 = 4
  const val space6 = 6
  const val space8 = 8
}

internal object HandTokenType {
  const val bodySize = 14
  const val bodyLine = 20
  const val displaySize = 22
  const val displayLine = 30
  const val headingSize = 18
  const val headingLine = 24
  const val messageSize = 15
  const val messageLine = 24
  const val metaSize = 12
  const val metaLine = 18
  const val titleSize = 15
  const val titleLine = 22
}

internal object HandTokenWords {
  const val stateEmpty = "idle"
  const val monoAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
  const val monoUnknown = '?'
  val need =
    mapOf(
      "long" to "Long turn",
      "nosup" to "No supervisor",
      "quiet" to "Quiet turn"
    )
  val needRef = listOf("decision", "report", "attempt", "task")
}
