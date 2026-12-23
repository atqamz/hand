package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.nio.ByteBuffer
import java.util.zip.CRC32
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

class DocImageCauseTest {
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
}
