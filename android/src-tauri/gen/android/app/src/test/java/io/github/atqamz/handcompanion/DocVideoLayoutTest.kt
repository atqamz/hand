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

  @Test
  fun theVideoControlsOfferMuteAndFullScreen() {
    var labels = emptyList<String>()
    var muted = 0
    var full = 0
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      labels = taps.labels()
      taps.tap("Mute")
      taps.tap("Full screen")
    }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) {
        DocScreen(
          "f000000000007",
          "reports/t12/run.mp4",
          DocState(node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000), audio = Playback(false, 41_000, 95_000), loading = false),
          {},
          {},
          {},
          {},
          {},
          DocTools(mute = { muted++ }, fullScreen = { full++ })
        )
      }
    }
    assertTrue("$labels", "Mute" in labels)
    assertTrue("$labels", "Full screen" in labels)
    assertEquals(1, muted)
    assertEquals(1, full)
  }

  @Test
  fun theMuteAndFullScreenButtonsNameTheMutedAndFullState() {
    var labels = emptyList<String>()
    lateinit var view: View
    frames.onFrame = { labels = Taps(view).labels() }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) {
        DocScreen(
          "f000000000007",
          "reports/t12/run.mp4",
          DocState(
            node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000),
            audio = Playback(false, 41_000, 95_000, muted = true, fullscreen = true),
            loading = false
          ),
          {},
          {},
          {},
          {},
          {}
        )
      }
    }
    assertTrue("$labels", "Unmute" in labels)
    assertTrue("$labels", "Exit full screen" in labels)
    assertTrue("$labels", "Back" in labels)
    assertTrue("$labels", "Mute" !in labels)
    assertTrue("$labels", "Full screen" !in labels)
  }

  @Test
  fun theFullScreenBackButtonLeavesFullScreen() {
    var full = 0
    var back = 0
    lateinit var view: View
    frames.onFrame = { Taps(view).tap("Back") }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) {
        DocScreen(
          "f000000000007",
          "reports/t12/run.mp4",
          DocState(
            node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000),
            audio = Playback(false, 41_000, 95_000, fullscreen = true),
            loading = false
          ),
          { back++ },
          {},
          {},
          {},
          {},
          DocTools(fullScreen = { full++ })
        )
      }
    }
    assertEquals(1, full)
    assertEquals(0, back)
  }

  @Test
  fun fullScreenKeepsBackAndEveryControlOnScreen() {
    val wrong = mutableListOf<String>()
    for ((name, device) in devices) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      for ((width, height) in shapes) {
        val state =
          DocState(
            node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000),
            audio = Playback(false, 41_000, 95_000, width = width, height = height, fullscreen = true),
            loading = false
          )
        lateinit var view: View
        var picture = Rect.Zero
        var whole = Rect.Zero
        frames.onFrame = {
          val taps = Taps(view)
          val screen = Rect(0f, 0f, view.width.toFloat(), view.height.toFloat())
          val density = view.resources.displayMetrics.density
          val back = taps.rect("Back")
          val exit = taps.rect("Exit full screen")
          val mute = taps.rect("Mute")
          val play = taps.rect("Play")
          val bar = taps.slider()
          val time = taps.rect("0:41")
          val labels = taps.labels()
          for ((part, at) in listOf("Back" to back, "Exit full screen" to exit, "Mute" to mute, "Play" to play, "slider" to bar, "time" to time)) {
            if (!screen.holds(at) || at.height < 1f) wrong += "$name ${width}x$height: $part is off the screen: $at in $screen"
            if (part in setOf("Back", "Exit full screen", "Mute", "Play") && (at.width < 48f * density - 0.5f || at.height < 48f * density - 0.5f)) {
              wrong += "$name ${width}x$height: $part is too small: $at"
            }
          }
          if ("Menu" in labels) wrong += "$name ${width}x$height: the normal header is still shown"
          if ("Full screen" in labels) wrong += "$name ${width}x$height: the full-screen button still says Full screen"
          if (!screen.holds(picture)) wrong += "$name ${width}x$height: the picture leaves the screen: $picture in $screen"
          if (picture != whole) wrong += "$name ${width}x$height: the picture is cut: $whole shows as $picture"
          if (picture.bottom > bar.top) wrong += "$name ${width}x$height: the picture covers the slider: $picture over $bar"
          if (picture.height < 64f * density) wrong += "$name ${width}x$height: the picture is too small: $picture"
          val wanted = width.toFloat() / height
          val got = picture.width / picture.height
          if (kotlin.math.abs(got / wanted - 1f) > 0.02f) wrong += "$name ${width}x$height: the shape is $got, not $wanted"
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
        if (picture == Rect.Zero) wrong += "$name ${width}x$height: no frame was drawn"
      }
    }
    assertEquals("", wrong.joinToString("\n"))
  }

  @Test
  fun theScreenTellsItsPlayerWhenItLeaves() {
    var left = 0
    paparazzi.snapshot {
      HandTheme(false) {
        DocScreen(
          "f000000000007",
          "reports/t12/note.m4a",
          DocState(node = DocNode("reports/t12/note.m4a", "note.m4a", "audio", false, 48_000), audio = Playback(true), loading = false),
          {},
          {},
          {},
          {},
          {},
          DocTools(leave = { left++ })
        )
      }
    }
    assertEquals(1, left)
  }

  @Test
  fun theVideoControlsSayWhatTheyAreAndWhatTheyWaitFor() {
    fun drawn(audio: Playback, check: (Taps) -> Unit) {
      lateinit var view: View
      frames.onFrame = { check(Taps(view)) }
      paparazzi.snapshot {
        view = LocalView.current
        HandTheme(false) {
          DocScreen(
            "f000000000007",
            "reports/t12/run.mp4",
            DocState(node = DocNode("reports/t12/run.mp4", "run.mp4", "video", false, 18_400_000), audio = audio, loading = false),
            {},
            {},
            {},
            {},
            {}
          )
        }
      }
    }
    var labels = emptyList<String>()
    var bar = 0f
    drawn(Playback(false, 41_000, 95_000)) {
      labels = it.labels()
      bar = it.slider().height
    }
    assertTrue("$labels", "0:41 of 1:35" in labels)
    assertTrue("$labels", "Position" in labels)
    assertTrue("$labels", "Loading…" !in labels)
    assertTrue("the slider is $bar px high", bar >= 48 * usualPhone.density.dpiValue / 160f)
    drawn(Playback(true, 41_000, 95_000, loading = true)) { labels = it.labels() }
    assertTrue("$labels", "Loading…" in labels && "Pause" in labels)
    drawn(Playback(false, 41_000, 95_000, "The video stopped.", retry = true)) { labels = it.labels() }
    assertTrue("$labels", "Retry" in labels && "Play" !in labels)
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
      val mute = taps.rect("Mute")
      val full = taps.rect("Full screen")
      val shown =
        listOfNotNull(
          "Back" to back,
          "Play" to play,
          "slider" to bar,
          "time" to time,
          "Mute" to mute,
          "Full screen" to full,
          error?.let { "error" to taps.rect(it) }
        )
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
