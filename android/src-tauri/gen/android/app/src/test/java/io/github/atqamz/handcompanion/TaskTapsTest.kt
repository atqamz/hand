package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.ScreenOrientation
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f000000000003"

private val asked =
  TaskDecision("d12", "t40", "open", "waiting", "Pin luvus to which version?", "Pin it?", createdAt = "2026-11-11T11:40:00Z")

private val unread =
  TaskReport("r90", "t40", "a62", "progress", "Three places install luvus", "Three places install luvus\n\nOnly ci.yaml floats.", "2026-11-11T11:31:00Z")

private val waiting =
  TaskState(
    detail =
      TaskDetail(
        task = TaskInfo("t40", "Pin the luvus version in CI", "", "hand", "active", "", "", ""),
        pill = "running",
        openDecisions = listOf(asked),
        decisions = listOf(asked),
        unread = listOf(unread),
        reports = listOf(unread),
        events = listOf(TaskEvent(2, "2026-11-11T11:40:00Z", "decision.asked", "d12 asked", "t40"))
      ),
    loading = false
  )

class TaskTapsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 3000), snapshotHandler = frames)

  private val did = mutableListOf<String>()

  private fun shown(state: TaskState, act: Taps.() -> Unit) {
    lateinit var view: View
    frames.onFrame = { Taps(view).act() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        TaskScreen(
          FLEET,
          "t40",
          state,
          {},
          {},
          { did += "read $it" },
          { did += "open ${(it as? ThreadTarget.Decision)?.ref}" },
          { did += "history" }
        )
      }
    }
  }

  @Test
  fun whatWaitsIsThereOnceAndEachKeyNamesItsItem() {
    var labels = emptyList<String>()
    shown(waiting) {
      labels = labels()
      tap("Answer d12")
      tap("Pin luvus to which version?")
      tap("Mark r90 read")
      tap("History")
      assertTrue(size("Three places install luvus").second >= 48f)
      tap("Three places install luvus")
    }
    assertEquals(listOf("open d12", "open d12", "read r90", "history", "open null"), did)
    assertEquals(1, labels.count { it == "Pin luvus to which version?" })
    assertEquals(1, labels.count { it == "Three places install luvus" })
    assertFalse("the history is closed", labels.any { "d12 asked" in it })
  }

  @Test
  fun aFirstLineTooLongForATitleIsStillReadWhole() {
    val long = "The e2e image and install.sh already pin the runtime, so only the workflow file floats and I pin it."
    val report = unread.copy(summary = long, body = long)
    var labels = emptyList<String>()
    shown(waiting.copy(waiting = listOf(Waiting.Unread(report)))) { labels = labels() }
    assertEquals(2, labels.count { it == long })
  }

  @Test
  fun aShortFirstLineWithALinkKeepsTheLink() {
    val line = "Log: [run 5](https://example.test/run/5)"
    val report = unread.copy(summary = line, body = "$line\n\nOnly ci.yaml floats.")
    var links = emptyList<Int>()
    shown(waiting.copy(waiting = listOf(Waiting.Unread(report)))) { links = links("Log: ") }
    assertEquals(1, links.sum())
  }

  @Test
  fun theTimeOfADecisionStaysOnOneLineOnANarrowPhoneWithLargeText() {
    paparazzi.unsafeUpdateConfig(
      DeviceConfig.NEXUS_4.copy(screenWidth = 720, screenHeight = 3000, fontScale = 1.5f, orientation = ScreenOrientation.PORTRAIT)
    )
    val time = localTime(asked.createdAt)!!
    var heights = 0 to 0
    shown(waiting) { heights = leafHeight(time) to leafHeight("d12") }
    assertTrue("$heights", heights.second > 0 && heights.first < heights.second * 3 / 2)
  }

  @Test
  fun theHistoryOpensAndTheKeysAreBigEnoughOnASmallPhoneWithLargeText() {
    paparazzi.unsafeUpdateConfig(
      DeviceConfig.NEXUS_4.copy(screenHeight = 3000, fontScale = 1.5f, orientation = ScreenOrientation.PORTRAIT)
    )
    var labels = emptyList<String>()
    var small = emptyList<String>()
    shown(waiting.copy(history = true)) {
      labels = labels()
      small = listOf("Answer d12", "Mark r90 read", "History").filter { size(it).second < 48f }
    }
    assertTrue("the history is open", labels.any { "d12 asked" in it })
    assertEquals(emptyList<String>(), small)
  }
}
