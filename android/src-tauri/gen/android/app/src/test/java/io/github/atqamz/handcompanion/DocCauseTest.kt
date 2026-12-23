package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.nio.ByteBuffer
import java.util.zip.CRC32
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private fun header(width: Int, height: Int): ByteArray {
  fun chunk(type: String, data: ByteArray): ByteArray {
    val body = type.toByteArray() + data
    val sum = CRC32().also { it.update(body) }.value.toInt()
    return ByteBuffer.allocate(body.size + 8).putInt(data.size).put(body).putInt(sum).array()
  }
  val signature = byteArrayOf(-119, 80, 78, 71, 13, 10, 26, 10)
  val size = ByteBuffer.allocate(13).putInt(width).putInt(height).put(8).put(2).array()
  return signature + chunk("IHDR", size) + chunk("IDAT", ByteArray(8)) + chunk("IEND", ByteArray(0))
}

class DocCauseTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  private fun shown(bytes: ByteArray): List<String> {
    var labels = emptyList<String>()
    lateinit var view: View
    frames.onFrame = { labels = Taps(view).labels() }
    val state = DocState(node = DocNode("reports/p.png", "p.png", "image", false, 48211), image = bytes, loading = false)
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme { DocScreen("f000000000007", "reports/p.png", state, {}, {}, {}, {}, {}) }
    }
    return labels
  }

  @Test
  fun aPictureThatCannotBeDecodedSaysWhyAndWhatToDo() {
    val damaged = shown("not a picture".toByteArray())
    assertTrue("$damaged", "This image can't be read." in damaged)
    assertTrue("$damaged", "The file may be damaged. Open it on the host." in damaged)
    val huge = shown(header(20_000, 20_000))
    assertTrue("$huge", "This image is too large to show here." in huge)
    assertTrue("$huge", "It has too many pixels to decode. Open it on the host." in huge)
  }

  @Test
  fun aPreviewThatCannotBeFetchedHasTheRetryThatItNames() {
    val path = "reports/page one.html"
    val model =
      DocModel(
        "f000000000007",
        path,
        PageBoard(2000),
        files = FileSource { _, _ -> throw FileFailed(BoardError.Unreachable) }
      )
    runBlocking { model.load() }
    var retried = 0
    var labels = emptyList<String>()
    lateinit var view: View
    frames.onFrame = {
      labels = Taps(view).labels()
      Taps(view).tap("Retry")
    }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme { DocScreen("f000000000007", path, model.state.value, {}, { retried++ }, {}, {}, {}) }
    }
    val cause = "The Board could not be reached. Check the host, then Retry."
    assertTrue("$labels", "The preview could not be loaded. $cause The source is shown instead." in labels)
    assertEquals(1, retried)
  }
}
