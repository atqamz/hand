package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.view.InputDevice
import android.view.MotionEvent
import android.view.View
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import com.android.resources.ScreenOrientation
import java.io.ByteArrayOutputStream
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val ZOOM_FLEET = "f000000000007"
private val zoomImageNode = DocNode("reports/flow.png", "flow.png", "image", false, 48_211)
private val zoomPdfNode = DocNode("reports/paper.pdf", "paper.pdf", "pdf", false, 310_000)

private fun shotPng(width: Int, height: Int): ByteArray {
  val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
  bitmap.eraseColor(Color.rgb(236, 240, 244))
  val canvas = Canvas(bitmap)
  val paint = Paint().apply { color = Color.rgb(46, 110, 180) }
  canvas.drawRect(20f, 20f, width * 0.7f, height * 0.6f, paint)
  val out = ByteArrayOutputStream()
  bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
  return out.toByteArray()
}

private fun pageBitmap(width: Int, height: Int): Bitmap {
  val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
  val canvas = Canvas(bitmap)
  canvas.drawColor(Color.WHITE)
  val paint = Paint().apply { color = Color.rgb(46, 110, 180) }
  canvas.drawRect(width * 0.1f, height * 0.1f, width * 0.9f, height * 0.2f, paint)
  return bitmap
}

private fun bodyCenter(view: View) = Offset(view.width / 2f, view.height * 0.6f)

private fun touch(view: View, action: Int, at: Offset, millis: Long) {
  val event = MotionEvent.obtain(1_000, millis, action, at.x, at.y, 0)
  view.dispatchTouchEvent(event)
  event.recycle()
}

private fun touchTwo(view: View, action: Int, first: Offset, second: Offset, millis: Long) {
  val properties =
    arrayOf(
      MotionEvent.PointerProperties().apply {
        id = 0
        toolType = MotionEvent.TOOL_TYPE_FINGER
      },
      MotionEvent.PointerProperties().apply {
        id = 1
        toolType = MotionEvent.TOOL_TYPE_FINGER
      }
    )
  val coords =
    arrayOf(
      MotionEvent.PointerCoords().apply {
        x = first.x
        y = first.y
        pressure = 1f
        size = 1f
      },
      MotionEvent.PointerCoords().apply {
        x = second.x
        y = second.y
        pressure = 1f
        size = 1f
      }
    )
  val event =
    MotionEvent.obtain(
      1_000,
      millis,
      action,
      2,
      properties,
      coords,
      0,
      0,
      1f,
      1f,
      0,
      0,
      InputDevice.SOURCE_TOUCHSCREEN,
      0
    )
  view.dispatchTouchEvent(event)
  event.recycle()
}

class DocZoomTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Test
  fun aDesktopScreenshotKeepsMoreThanTwoMillionPixelsOnItsPage() {
    val bytes = shotPng(3000, 2000)
    val page = decodePage(bytes)
    assertEquals(3000, page?.width)
    assertEquals(2000, page?.height)
    val shared = decodeBounded(bytes)
    assertEquals(true, shared != null && shared.width.toLong() * shared.height <= MAX_PIXELS)
  }

  @Test
  fun doubleTapZoomsAroundThePointAndAgainResets() {
    val at = Offset(300f, 100f)
    val zoomed = doubleTapZoom(ZoomView(), at, 400, 800)
    assertEquals(2.5f, zoomed.scale, 0.001f)
    val screenX = 200f + zoomed.x + zoomed.scale * (at.x - 200f)
    val screenY = 400f + zoomed.y + zoomed.scale * (at.y - 400f)
    assertEquals(at.x, screenX, 0.01f)
    assertEquals(at.y, screenY, 0.01f)
    assertEquals(ZoomView(), doubleTapZoom(zoomed, at, 400, 800))
  }

  @Test
  fun pinchZoomsAndPanStaysInsideTheViewport() {
    val zoomed = pinchZoom(ZoomView(), 2f, Offset.Zero, Offset(200f, 400f), 400, 800)
    assertEquals(2f, zoomed.scale, 0.001f)
    assertEquals(0f, zoomed.x, 0.001f)
    val panned = panZoom(zoomed, Offset(1_000f, -1_000f), 400, 800)
    assertEquals(200f, panned.x, 0.01f)
    assertEquals(-400f, panned.y, 0.01f)
    assertEquals(ZoomView(), pinchZoom(zoomed, 0.1f, Offset.Zero, Offset(200f, 400f), 400, 800))
    assertEquals(ZOOM_MAX, clampZoom(ZoomView(99f, 999f, -999f), 400, 800).scale, 0.001f)
  }

  @Test
  fun aDoubleTapOnThePictureShowsResetZoomAndResetClearsIt() {
    val bytes = shotPng(400, 240)
    val state = DocState(node = zoomImageNode, image = bytes, loading = false)
    var frame = 0
    lateinit var view: View
    var zoomed = false
    var back = false
    var reset = false
    frames.onFrame = {
      frame++
      val taps = Taps(view)
      when (frame) {
        1 -> touch(view, MotionEvent.ACTION_DOWN, bodyCenter(view), 1_000)
        2 -> touch(view, MotionEvent.ACTION_UP, bodyCenter(view), 1_040)
        3 -> touch(view, MotionEvent.ACTION_DOWN, bodyCenter(view), 1_120)
        4 -> touch(view, MotionEvent.ACTION_UP, bodyCenter(view), 1_160)
        8 -> {
          val labels = taps.labels()
          zoomed = "Reset zoom" in labels
          back = "Back" in labels
          if (zoomed) taps.tap("Reset zoom")
        }
        10 -> reset = "Reset zoom" !in taps.labels()
      }
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 1_300L, fps = 10) {
      view = LocalView.current
      HandTheme(false) { DocScreen(ZOOM_FLEET, zoomImageNode.path, state, {}, {}, {}, {}, {}) }
    }
    assertTrue("double tap did not zoom", zoomed)
    assertTrue("Back left the screen", back)
    assertTrue("Reset zoom did not reset", reset)
  }

  @Test
  fun aTwoFingerSpreadZoomsThePicture() {
    val bytes = shotPng(400, 240)
    val state = DocState(node = zoomImageNode, image = bytes, loading = false)
    var frame = 0
    lateinit var view: View
    var zoomed = false
    frames.onFrame = {
      frame++
      val taps = Taps(view)
      val at = bodyCenter(view)
      when (frame) {
        1 -> touch(view, MotionEvent.ACTION_DOWN, Offset(at.x - 20f, at.y), 1_000)
        2 ->
          touchTwo(
            view,
            MotionEvent.ACTION_POINTER_DOWN or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT),
            Offset(at.x - 20f, at.y),
            Offset(at.x + 20f, at.y),
            1_040
          )
        3 -> touchTwo(view, MotionEvent.ACTION_MOVE, Offset(at.x - 60f, at.y), Offset(at.x + 60f, at.y), 1_080)
        4 -> touchTwo(view, MotionEvent.ACTION_MOVE, Offset(at.x - 90f, at.y), Offset(at.x + 90f, at.y), 1_120)
        5 ->
          touchTwo(
            view,
            MotionEvent.ACTION_POINTER_UP or (1 shl MotionEvent.ACTION_POINTER_INDEX_SHIFT),
            Offset(at.x - 90f, at.y),
            Offset(at.x + 90f, at.y),
            1_160
          )
        6 -> touch(view, MotionEvent.ACTION_UP, Offset(at.x - 90f, at.y), 1_200)
        9 -> zoomed = "Reset zoom" in taps.labels()
      }
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 1_400L, fps = 10) {
      view = LocalView.current
      HandTheme(false) { DocScreen(ZOOM_FLEET, zoomImageNode.path, state, {}, {}, {}, {}, {}) }
    }
    assertTrue("pinch did not zoom", zoomed)
  }

  @Test
  fun zoomSurvivesAReloadAndRetry() {
    val bytes = shotPng(400, 240)
    val live = DocState(node = zoomImageNode, image = bytes, loading = false)
    val failed = DocState(node = zoomImageNode, loading = false, problem = "The Board could not be reached.")
    var state by mutableStateOf(live)
    var frame = 0
    lateinit var view: View
    var zoomed = false
    var regained = false
    frames.onFrame = {
      frame++
      val taps = Taps(view)
      when (frame) {
        1 -> touch(view, MotionEvent.ACTION_DOWN, bodyCenter(view), 1_000)
        2 -> touch(view, MotionEvent.ACTION_UP, bodyCenter(view), 1_040)
        3 -> touch(view, MotionEvent.ACTION_DOWN, bodyCenter(view), 1_120)
        4 -> touch(view, MotionEvent.ACTION_UP, bodyCenter(view), 1_160)
        8 -> {
          zoomed = "Reset zoom" in taps.labels()
          if (zoomed) state = failed
        }
        11 -> state = live
        15 -> regained = "Reset zoom" in taps.labels()
      }
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 1_900L, fps = 10) {
      view = LocalView.current
      val shown = state
      HandTheme(false) { DocScreen(ZOOM_FLEET, zoomImageNode.path, shown, {}, {}, {}, {}, {}) }
    }
    assertTrue("double tap did not zoom", zoomed)
    assertTrue("the zoom was lost through reload and retry", regained)
  }

  @Test
  fun aPdfPageStillScrollsWithOneFingerAtNormalSize() {
    val tallPage = pageBitmap(400, 2400)
    val state = DocState(node = zoomPdfNode, pdfPages = 3, loading = false)
    var frame = 0
    lateinit var view: View
    var pages = emptyList<String>()
    frames.onFrame = {
      frame++
      val taps = Taps(view)
      val at = Offset(view.width / 2f, view.height * 0.7f)
      when (frame) {
        1 -> touch(view, MotionEvent.ACTION_DOWN, at, 1_000)
        2 -> touch(view, MotionEvent.ACTION_MOVE, Offset(at.x, at.y - 150f), 1_050)
        3 -> touch(view, MotionEvent.ACTION_MOVE, Offset(at.x, at.y - 300f), 1_100)
        4 -> touch(view, MotionEvent.ACTION_MOVE, Offset(at.x, at.y - 450f), 1_150)
        5 -> touch(view, MotionEvent.ACTION_MOVE, Offset(at.x, at.y - 600f), 1_200)
        6 -> touch(view, MotionEvent.ACTION_UP, Offset(at.x, at.y - 600f), 1_250)
        9 -> pages = taps.labels().filter { it.startsWith("Page ") }
      }
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 1_400L, fps = 10) {
      view = LocalView.current
      HandTheme(false) { DocScreen(ZOOM_FLEET, zoomPdfNode.path, state, {}, {}, {}, {}, {}, DocTools(drawn = { _, _ -> tallPage })) }
    }
    assertTrue("page 2 did not scroll in: $pages", "Page 2 of 3" in pages)
  }

  @Test
  fun theReviewLayoutKeepsBackAndResetZoomReachableInEveryPhoneAndTheme() {
    val bytes = shotPng(400, 240)
    val image = DocState(node = zoomImageNode, image = bytes, loading = false)
    val pdf = DocState(node = zoomPdfNode, pdfPages = 2, loading = false)
    val page = pageBitmap(360, 480)
    val small =
      DeviceConfig.PIXEL_5.copy(screenWidth = 720, screenHeight = 1280, xdpi = 320, ydpi = 320, density = Density.XHIGH)
    val side = DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1080, orientation = ScreenOrientation.LANDSCAPE)
    val phones =
      listOf(
        "usual" to DeviceConfig.PIXEL_5,
        "small" to small,
        "side" to side,
        "usual 1.5" to DeviceConfig.PIXEL_5.copy(fontScale = 1.5f),
        "small 1.5" to small.copy(fontScale = 1.5f),
        "side 1.5" to side.copy(fontScale = 1.5f)
      )
    val wrong = mutableListOf<String>()
    for ((name, device) in phones) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      for (dark in listOf(false, true)) {
        for (pdfPage in listOf(false, true)) {
          val kind = if (pdfPage) "pdf" else "image"
          lateinit var view: View
          var back = Rect.Zero
          var reset = Rect.Zero
          var labels = emptyList<String>()
          var screen = Rect.Zero
          var density = 1f
          var smallTargets = emptyList<String>()
          frames.onFrame = {
            val taps = Taps(view)
            back = taps.rect("Back")
            reset = taps.rect("Reset zoom")
            labels = taps.labels()
            smallTargets = taps.undersized()
            screen = Rect(0f, 0f, view.width.toFloat(), view.height.toFloat())
            density = view.resources.displayMetrics.density
          }
          val memory = ZoomMemory().apply { set(if (pdfPage) "page:0" else "image", ZoomView(2.5f, 30f, 20f)) }
          paparazzi.snapshot {
            view = LocalView.current
            HandTheme(dark) {
              if (pdfPage) {
                DocScreen(
                  ZOOM_FLEET,
                  zoomPdfNode.path,
                  pdf,
                  {},
                  {},
                  {},
                  {},
                  {},
                  DocTools(drawn = { _, _ -> page }),
                  zoomMemory = memory
                )
              } else {
                DocScreen(
                  ZOOM_FLEET,
                  zoomImageNode.path,
                  image,
                  {},
                  {},
                  {},
                  {},
                  {},
                  zoomMemory = memory
                )
              }
            }
          }
          val where = "$name dark=$dark $kind"
          if (!screen.holds(back)) wrong += "$where: Back off the screen: $back in $screen"
          if (back.width < 1f || back.height < 1f) wrong += "$where: Back has no size: $back"
          if (smallTargets.isNotEmpty()) wrong += "$where: small targets $smallTargets"
          if (!screen.holds(reset)) wrong += "$where: Reset zoom off the screen: $reset in $screen"
          if (reset.left < 16f * density - 0.5f || reset.right > screen.right - 16f * density + 0.5f) {
            wrong += "$where: Reset zoom leaves the 16 dp inset: $reset in $screen"
          }
          if (reset.height < 48f * density - 0.5f) wrong += "$where: Reset zoom is too small: $reset"
          if (back.overlaps(reset)) wrong += "$where: Back overlaps Reset zoom: $back, $reset"
          if (pdfPage && "Page 1 of 2" !in labels) wrong += "$where: the page label is missing"
        }
      }
    }
    assertEquals("", wrong.joinToString("\n"))
  }

  private fun Rect.holds(other: Rect) =
    other.left >= left && other.top >= top && other.right <= right && other.bottom <= bottom
}
