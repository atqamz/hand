package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.foundation.layout.Box
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import com.android.resources.ScreenOrientation
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val usualPhone = DeviceConfig.PIXEL_5

private val smallPhone =
  DeviceConfig.PIXEL_5.copy(screenWidth = 720, screenHeight = 1280, xdpi = 320, ydpi = 320, density = Density.XHIGH)

private val sidePhone =
  DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1080, orientation = ScreenOrientation.LANDSCAPE)

private val smallSidePhone = smallPhone.copy(screenWidth = 1280, screenHeight = 720, orientation = ScreenOrientation.LANDSCAPE)

private val devices =
  listOf(
    "usual" to usualPhone,
    "small" to smallPhone,
    "side" to sidePhone,
    "usual, large text" to usualPhone.copy(fontScale = 1.5f),
    "small, large text" to smallPhone.copy(fontScale = 1.5f),
    "side, large text" to sidePhone.copy(fontScale = 1.5f),
    "small side, large text" to smallSidePhone.copy(fontScale = 1.5f)
  )

private val shapes = listOf(1080 to 2400, 1920 to 1080)

class DocVideoLayoutTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Test
  fun theControlsStayOnTheScreenAndThePictureFitsTheRest() {
    val wrong = mutableListOf<String>()
    for ((name, device) in devices) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      for ((width, height) in shapes) {
        for (error in listOf(null, "The video stopped with an error.")) {
          val case = "$name ${width}x$height${if (error == null) "" else " with an error"}"
          wrong += faults(width, height, error).map { "$case: $it" }
        }
      }
    }
    assertEquals("", wrong.joinToString("\n"))
  }

  private fun faults(width: Int, height: Int, error: String?): List<String> {
    val state =
      DocState(
        node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000),
        audio = Playback(false, 41_000, 95_000, error, width, height),
        loading = false
      )
    lateinit var view: View
    var picture = Rect.Zero
    var whole = Rect.Zero
    val found = mutableListOf<String>()
    frames.onFrame = {
      val taps = Taps(view)
      val screen = Rect(0f, 0f, view.width.toFloat(), view.height.toFloat())
      val back = taps.rect("Back")
      val play = taps.rect("Play")
      val bar = taps.slider()
      val time = taps.rect("0:41")
      val shown = listOfNotNull("Back" to back, "Play" to play, "slider" to bar, "time" to time, error?.let { "error" to taps.rect(it) })
      for ((part, at) in shown) {
        if (!screen.holds(at) || at.height < 1f) found += "$part is off the screen: $at in $screen"
      }
      if (!screen.holds(picture)) found += "the picture leaves the screen: $picture in $screen"
      if (picture != whole) found += "the picture is cut: $whole shows as $picture"
      if (picture.top < back.bottom) found += "the picture covers Back: $picture over $back"
      if (picture.bottom > bar.top) found += "the picture covers the slider: $picture over $bar"
      if (picture.height < 64f * view.resources.displayMetrics.density) found += "the picture is too small: $picture"
      val wanted = width.toFloat() / height
      val got = picture.width / picture.height
      if (kotlin.math.abs(got / wanted - 1f) > 0.02f) found += "the shape is $got, not $wanted"
    }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) {
        DocScreen(
          "f000000000007",
          state.node!!.path,
          state,
          {},
          {},
          {},
          {},
          {},
          DocTools(
            video = { _, modifier ->
              Box(
                modifier.onGloballyPositioned {
                  picture = it.boundsInRoot()
                  whole = Rect(it.positionInRoot(), androidx.compose.ui.geometry.Size(it.size.width.toFloat(), it.size.height.toFloat()))
                }
              )
            }
          )
        )
      }
    }
    assertTrue("no frame was drawn", picture != Rect.Zero)
    return found
  }

  private fun Rect.holds(other: Rect) =
    other.left >= left && other.top >= top && other.right <= right && other.bottom <= bottom
}
