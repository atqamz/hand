package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.input.TextFieldValue
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.io.ByteArrayOutputStream
import java.util.TimeZone
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val NAME = "20261121-101500-1-broken.png"

class AttachmentCardsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2000), snapshotHandler = frames)

  private val shot = Shot(n = 1, name = NAME, label = "broken.png", image = true)

  @Test
  fun tappingAFailedCardAsksAgain() {
    var retried = 0
    lateinit var view: View
    frames.onFrame = { Taps(view).tap("could not load, tap to retry") }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        AttachedLoaded(shot, Loaded.Failed) { retried++ }
      }
    }
    assertEquals(1, retried)
  }

  @Test
  fun aBusyCardIsNotATapTarget() {
    lateinit var view: View
    var labels = emptyList<String>()
    frames.onFrame = { labels = Taps(view).labels() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        AttachedLoaded(shot, Loaded.Busy) {}
      }
    }
    assertTrue("loading" in labels)
    assertTrue("could not load, tap to retry" !in labels)
  }

  @Test
  fun aDrawnPictureIsNamedByItsLabel() {
    val bitmap = android.graphics.Bitmap.createBitmap(40, 30, android.graphics.Bitmap.Config.ARGB_8888)
    lateinit var view: View
    var labels = emptyList<String>()
    frames.onFrame = { labels = Taps(view).labels() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        AttachedLoaded(shot, Loaded.Ready(bitmap)) {}
      }
    }
    assertTrue(labels.toString(), "broken.png" in labels)
  }

  @Test
  fun yourOwnPicturesAndFilesOpenInTheDocumentViewer() {
    val png = ByteArrayOutputStream()
    android.graphics.Bitmap.createBitmap(40, 30, android.graphics.Bitmap.Config.ARGB_8888)
      .compress(android.graphics.Bitmap.CompressFormat.PNG, 100, png)
    val loader =
      AttachmentLoader(
        object : FileSource {
          override fun file(fleet: String, path: String) = png.toByteArray()
        },
        Dispatchers.Unconfined
      )
    runBlocking { loader.image("f00000000e0aa", NAME) }
    val log = "20261121-101500-2-run.log"
    val entries =
      listOf(
        TimelineEntry(
          role = "operator",
          at = "2026-11-02T10:00:00Z",
          input = 1,
          delivery = "delivered",
          delivered = "2026-11-02T10:00:00Z",
          text = "[attachment 1] [attachment 2] [attachment 3]",
          shots =
            listOf(
              shot,
              Shot(n = 2, name = log, label = "run.log", kind = "log"),
              Shot(n = 3, name = "20261121-101500-3-old.log", label = "old.log", missing = true)
            )
        )
      )
    val state = ChatState(page = pageKeys(entries), before = 0, to = 1, live = true, loading = false)
    val opened = mutableListOf<ThreadTarget>()
    var missingOpens = true
    lateinit var view: View
    frames.onFrame = {
      opened.clear()
      Taps(view).tap("broken.png")
      Taps(view).tap("run.log")
      missingOpens = runCatching { Taps(view).tap("old.log") }.isSuccess
    }
    paparazzi.snapshot {
      CompositionLocalProvider(LocalAttachments provides loader) {
        HandTheme(false) {
          view = LocalView.current
          ChatScreen(
            "f00000000e0aa",
            state,
            onOlder = {},
            onRetry = {},
            onRetryOlder = {},
            onScrolled = {},
            onTarget = { opened += it },
            zone = TimeZone.getTimeZone("UTC"),
            head = chatHead(Supervisor(ref = "s1", harness = "claude", model = "", effort = "", status = "running", live = true, pending = 0, resumable = false), "idle"),
            input = remember { mutableStateOf(TextFieldValue("")) }
          )
        }
      }
    }
    assertEquals(listOf(ThreadTarget.Doc("inbox/$NAME"), ThreadTarget.Doc("inbox/$log")), opened.toList())
    assertTrue(!missingOpens)
  }
}
