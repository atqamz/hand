package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot as State
import androidx.compose.ui.InternalComposeUiApi
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.text.input.TextFieldValue
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

@OptIn(InternalComposeUiApi::class)
class ChatJumpTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  private fun entry(n: Int) =
    TimelineEntry(
      role = "operator",
      at = "2026-11-02T10:%02d:00Z".format(n),
      input = n.toLong(),
      delivery = "delivered",
      delivered = "2026-11-02T10:00:00Z",
      text = "message $n"
    )

  private fun scrollTo(view: View, index: Int) {
    fun walk(node: SemanticsNode): List<SemanticsNode> = listOf(node) + node.children.flatMap(::walk)
    val list =
      walk((view as ViewRootForTest).semanticsOwner.rootSemanticsNode)
        .first { SemanticsActions.ScrollToIndex in it.config }
    checkNotNull(list.config[SemanticsActions.ScrollToIndex].action).invoke(index)
  }

  @Test
  fun theChatGoesToAFoundMessageOnceForEachShow() {
    val page = pageKeys((1..40).map(::entry))
    var state by
      mutableStateOf(
        ChatState(page = page, before = 0, to = 1, live = true, loading = false, focus = page[29].key, jump = Jump())
      )
    var document by mutableStateOf(false)
    var frame = 0
    var before = emptyList<String>()
    var back = emptyList<String>()
    var again = emptyList<String>()
    lateinit var view: View
    val seen = { Taps(view).labels().filter { it.startsWith("message ") } }
    frames.onFrame = {
      when (frame++) {
        5 -> scrollTo(view, 0)
        10 -> before = seen()
        11 -> document = true
        14 -> document = false
        19 -> {
          back = seen()
          state = state.copy(jump = Jump())
        }
        24 -> again = seen()
      }
      State.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 2600L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        val holder = rememberSaveableStateHolder()
        if (document) {
          holder.SaveableStateProvider("doc") { Text("document") }
        } else {
          holder.SaveableStateProvider("fleet") {
            ChatScreen(
              "f00000000e0aa",
              state,
              onOlder = {},
              onRetry = {},
              onRetryOlder = {},
              onScrolled = {},
              onTarget = {},
              zone = TimeZone.getTimeZone("UTC"),
              head = chatHead(Supervisor(ref = "s1", harness = "claude", model = "", effort = "", status = "running", live = true, pending = 0, resumable = false), "idle"),
              input = remember { mutableStateOf(TextFieldValue("")) }
            )
          }
        }
      }
    }
    assertTrue("$before", "message 1" in before && "message 30" !in before)
    assertEquals(before, back)
    assertTrue("$again", "message 30" in again)
  }
}
