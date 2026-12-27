package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val ASK = "Ask about this"

private const val FLEET = "f000000000003"

private val task = TaskInfo(ref = "t40", title = "Pin the luvus version in CI")

private val pages: List<Pair<String, @Composable (() -> Unit) -> Unit>> =
  listOf(
    "r90" to { ask ->
      val report = TaskReport(ref = "r90", task = "t40", attempt = "a62", status = "done", summary = "Pinned", body = "", createdAt = "")
      ReportScreen(FLEET, "r90", ReportState(ReportDetail(report, task), loading = false), {}, {}, {}, {}, ask)
    },
    "t40" to { ask ->
      TaskScreen(FLEET, "t40", TaskState(TaskDetail(task, "running"), loading = false), {}, {}, {}, {}, onAsk = ask)
    },
    "d12" to { ask ->
      val info = DecisionInfo("open", "Pin luvus to which version?", "", "")
      val detail = DecisionDetail(info, DecisionTask("t40", task.title), "CI broke.")
      DecisionScreen("d12", DecisionState(detail), {}, {}, {}, {}, {}, onAsk = ask)
    },
    "a62" to { ask ->
      val attempt = AttemptRecord(ref = "a62", task = "t40", harness = "copilot", status = "running", createdAt = "")
      val state = AttemptState(AttemptDetail(attempt, task, "running"), loading = false)
      AttemptScreen(FLEET, "a62", state, {}, {}, {}, {}, {}, onAsk = ask)
    }
  )

class AskAboutTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(
      deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2000, fontScale = 1.5f),
      snapshotHandler = frames
    )

  @Test
  fun everyItemPageAsksAboutItsItemFromAButtonOfFullHeight() {
    var shown by mutableStateOf(0)
    val asked = mutableListOf<String>()
    val small = mutableListOf<String>()
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      small += taps.undersized().filter { ASK in it }
      taps.tap(ASK)
    }
    val content: @Composable () -> Unit = {
      view = LocalView.current
      val (ref, page) = pages[shown]
      HandTheme(false) { page { asked += ref } }
    }
    for (index in pages.indices) {
      shown = index
      Snapshot.sendApplyNotifications()
      paparazzi.snapshot { content() }
    }
    assertEquals(pages.map { it.first }, asked)
    assertEquals(emptyList<String>(), small)
  }

  @Test
  fun aDecisionThatHasNotLoadedHasNoAskButton() {
    lateinit var view: View
    var taps = emptyList<String>()
    var frame = 0
    frames.onFrame = {
      frame++
      val found = runCatching { Taps(view).target(ASK) }.isSuccess
      if (found) taps += "frame $frame"
    }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) { DecisionScreen("d12", DecisionState(), {}, {}, {}, {}, {}) }
    }
    assertTrue(frame > 0)
    assertEquals(emptyList<String>(), taps)
  }
}
