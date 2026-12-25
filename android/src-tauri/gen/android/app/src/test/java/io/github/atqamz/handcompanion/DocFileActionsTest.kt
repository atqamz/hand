package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import com.android.resources.ScreenOrientation
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f000000000007"

private val binaryState =
  DocState(
    node = DocNode("reports/flow.bin", "flow.bin", "binary", false, 48_128),
    loading = false
  )

private val fileActionLabels =
  listOf("Open with another app", "Save to phone", "Share", "Copy the path on the host")

private val fileMenuStates =
  listOf(
    binaryState,
    DocState(node = DocNode("reports/standup.mp3", "standup.mp3", "audio", false, 2_400_000), audio = Playback(duration = 90_000), loading = false),
    DocState(node = DocNode("reports/demo.mp4", "demo.mp4", "video", false, 18_400_000), audio = Playback(duration = 90_000, width = 1280, height = 720), loading = false),
    DocState(node = DocNode("reports/paper.pdf", "paper.pdf", "pdf", false, 310_000), pdfPages = 2, loading = false),
    DocState(node = DocNode("reports/flow.png", "flow.png", "image", false, 48_211), image = byteArrayOf(1), loading = false),
    DocState(node = DocNode("reports/standup.md", "standup.md", "markdown", true, 410), blocks = emptyList(), loading = false),
    DocState(node = DocNode("reports/export.log", "export.log", "text", true, 1800), lines = emptyList(), loading = false),
    DocState(node = DocNode("reports/pages.html", "pages.html", "html", true, 1_240), lines = emptyList(), html = "<p>x</p>", loading = false),
    DocState(node = DocNode("reports/drawing.svg", "drawing.svg", "svg", true, 9_200), loading = false)
  )

private val filePhones =
  listOf(
    "usual" to DeviceConfig.PIXEL_5,
    "small" to DeviceConfig.PIXEL_5.copy(screenWidth = 720, screenHeight = 1280, xdpi = 320, ydpi = 320, density = Density.XHIGH),
    "side" to DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1080, orientation = ScreenOrientation.LANDSCAPE),
    "usual, large text" to DeviceConfig.PIXEL_5.copy(fontScale = 1.5f),
    "small, large text" to DeviceConfig.PIXEL_5.copy(screenWidth = 720, screenHeight = 1280, xdpi = 320, ydpi = 320, density = Density.XHIGH, fontScale = 1.5f)
  )

class DocFileActionsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Test
  fun everyFileHasTheMenuActionsAndTheNoViewerPageOffersThemAsButtons() {
    val wrong = mutableListOf<String>()
    val usual = filePhones.first().second
    paparazzi.unsafeUpdateConfig(deviceConfig = usual)
    for ((index, state) in fileMenuStates.withIndex()) {
      var labels = emptyList<String>()
      lateinit var view: View
      frames.onFrame = { labels = Taps(view).labels() }
      paparazzi.snapshot {
        view = LocalView.current
        HandTheme(false) { DocScreen(FLEET, state.node!!.path, state, {}, {}, {}, {}, {}, DocTools()) }
      }
      if ("Menu" !in labels) wrong += "${state.node?.name}: no three-dot menu"
      if (index == 0) {
        for (label in fileActionLabels) {
          if (labels.none { it == label }) wrong += "${state.node?.name}: no $label button"
        }
      }
    }
    for ((name, device) in filePhones) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      var labels = emptyList<String>()
      var bounds: Map<String, Rect> = emptyMap()
      lateinit var view: View
      frames.onFrame = {
        val taps = Taps(view)
        labels = taps.labels()
        bounds = fileActionLabels.associateWith { label ->
          val node = runCatching { taps.target(label) }.getOrNull()
          node ?: Rect.Zero
        }
        val density = view.resources.displayMetrics.density
        val screen = Rect(0f, 0f, view.width.toFloat(), view.height.toFloat())
        val inset = 16f * density
        for (label in fileActionLabels) {
          val at = bounds.getValue(label)
          if (at.isEmpty) {
            wrong += "$name: no $label button"
            continue
          }
          if (at.left < inset - 0.5f || at.right > screen.right - inset + 0.5f) {
            wrong += "$name: $label leaves the side inset: $at in $screen"
          }
          if (at.top < 0f || at.bottom > screen.bottom) {
            wrong += "$name: $label leaves the screen: $at in $screen"
          }
        }
        for (i in fileActionLabels.indices) {
          for (j in i + 1 until fileActionLabels.size) {
            val a = bounds.getValue(fileActionLabels[i])
            val b = bounds.getValue(fileActionLabels[j])
            if (!a.isEmpty && !b.isEmpty && a.overlaps(b)) {
              wrong += "$name: ${fileActionLabels[i]} overlaps ${fileActionLabels[j]}: $a, $b"
            }
          }
        }
        val tall = taps.undersized()
        if (tall.isNotEmpty()) wrong += "$name: small targets $tall"
      }
      paparazzi.snapshot {
        view = LocalView.current
        HandTheme(false) { DocScreen(FLEET, binaryState.node!!.path, binaryState, {}, {}, {}, {}, {}, DocTools()) }
      }
      if ("Menu" !in labels) wrong += "$name: no three-dot menu"
    }
    assertEquals("", wrong.joinToString("\n"))
  }
}
