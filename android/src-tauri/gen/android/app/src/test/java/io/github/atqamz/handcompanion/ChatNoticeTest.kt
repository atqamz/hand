package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.ui.InternalComposeUiApi
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

@OptIn(InternalComposeUiApi::class)
class ChatNoticeTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  private fun walk(node: SemanticsNode, live: Boolean): List<String> {
    val inside = live || SemanticsProperties.LiveRegion in node.config
    val own =
      if (inside && SemanticsProperties.Heading in node.config) {
        node.config[SemanticsProperties.Text].map { it.text }
      } else {
        emptyList()
      }
    return own + node.children.flatMap { walk(it, inside) }
  }

  @Test
  fun eachPageMessageIsAnnouncedAsAHeading() {
    val states =
      listOf(
        ChatState(loading = false, unpaired = true),
        ChatState(loading = false, refused = "Controls are off"),
        ChatState(loading = false, failed = true)
      )
    var announced = emptyList<String>()
    lateinit var view: View
    frames.onFrame = { announced = walk((view as ViewRootForTest).semanticsOwner.unmergedRootSemanticsNode, false) }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        Column {
          states.forEach { state ->
            Box(Modifier.height(200.dp)) {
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
    }
    assertEquals(
      listOf("No longer paired", "Controls are off", "Couldn't read the conversation."),
      announced
    )
  }
}
