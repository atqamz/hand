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

private val usualPhone = DeviceConfig.PIXEL_5

private val smallPhone =
  DeviceConfig.PIXEL_5.copy(screenWidth = 720, screenHeight = 1280, xdpi = 320, ydpi = 320, density = Density.XHIGH)

private val sidePhone =
  DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1080, orientation = ScreenOrientation.LANDSCAPE)

private val toolbarDevices =
  listOf(
    "usual" to usualPhone,
    "small" to smallPhone,
    "side" to sidePhone,
    "usual, large text" to usualPhone.copy(fontScale = 1.5f),
    "small, large text" to smallPhone.copy(fontScale = 1.5f),
    "side, large text" to sidePhone.copy(fontScale = 1.5f)
  )

private val toolbarText =
  DocState(
    node = DocNode("reports/export.log", "export.log", "text", true, 1800),
    lines = listOf("2026-11-20 08:15:01 start export"),
    loading = false
  )

private val toolbarButtons = listOf("Find", "Go to line", "Wrap: on", "Copy contents")

class DocToolbarLayoutTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Test
  fun theToolbarActionsStayInsideEveryScreenAndWrapWithoutOverlapping() {
    val wrong = mutableListOf<String>()
    for ((name, device) in toolbarDevices) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      lateinit var view: View
      var found = emptyList<String>()
      var bounds: Map<String, Rect> = emptyMap()
      frames.onFrame = {
        val taps = Taps(view)
        found = taps.labels()
        bounds = toolbarButtons.associateWith(taps::rect)
        val density = view.resources.displayMetrics.density
        val screen = Rect(0f, 0f, view.width.toFloat(), view.height.toFloat())
        val inset = 16f * density
        for (label in toolbarButtons) {
          val at = bounds.getValue(label)
          if (at.left < inset - 0.5f || at.right > screen.right - inset + 0.5f) {
            wrong += "$name: $label leaves the side inset: $at in $screen"
          }
          if (at.top < 0f || at.bottom > screen.bottom) {
            wrong += "$name: $label leaves the screen: $at in $screen"
          }
          if (at.width < 1f || at.height < 1f) {
            wrong += "$name: $label has no size: $at"
          }
        }
        for (i in toolbarButtons.indices) {
          for (j in i + 1 until toolbarButtons.size) {
            val a = bounds.getValue(toolbarButtons[i])
            val b = bounds.getValue(toolbarButtons[j])
            if (a.overlaps(b)) wrong += "$name: ${toolbarButtons[i]} overlaps ${toolbarButtons[j]}: $a, $b"
          }
        }
      }
      paparazzi.snapshot {
        view = LocalView.current
        HandTheme(false) { DocScreen("f000000000007", "reports/export.log", toolbarText, {}, {}, {}, {}, {}) }
      }
      for (label in toolbarButtons) {
        if (found.none { it.startsWith(label) }) wrong += "$name: no $label button"
      }
    }
    assertEquals("", wrong.joinToString("\n"))
  }
}
