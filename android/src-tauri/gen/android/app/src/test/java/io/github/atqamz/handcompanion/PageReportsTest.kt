package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f000000000003"
private const val LINK = "https://github.com/atqamz/hand/pull/1241"

private val info = TaskInfo(ref = "t40", title = "Pin the luvus version in CI", project = "hand", status = "active")

private val report =
  TaskReport(
    ref = "r90",
    task = "t40",
    attempt = "a62",
    status = "progress",
    summary = "**Three** places",
    body = "**Three** places\n\n- `ci.yaml` floats",
    createdAt = "2026-11-11T11:31:00Z"
  )

private val task =
  TaskState(
    detail =
      TaskDetail(
        task = info,
        pill = "running",
        unread = listOf(report),
        reports = listOf(report),
        delivered = listOf(TaskDeliverable(LINK, "PR"))
      ),
    loading = false
  )

private val attempt =
  AttemptState(
    detail =
      AttemptDetail(
        attempt = AttemptRecord(ref = "a62", task = "t40", harness = "codex", status = "running", createdAt = "2026-11-11T11:10:00Z"),
        task = info,
        state = "running",
        reports = listOf(report)
      ),
    loading = false
  )

class PageReportsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 3000), snapshotHandler = frames)

  private fun <T> read(read: Taps.() -> T, content: @Composable () -> Unit): T {
    lateinit var view: View
    var result: Result<T>? = null
    frames.onFrame = { result = runCatching { Taps(view).read() } }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) { content() }
    }
    return checkNotNull(result).getOrThrow()
  }

  @Composable private fun TaskPage(state: TaskState) = TaskScreen(FLEET, "t40", state, {}, {}, {}, {})

  @Composable private fun AttemptPage(state: AttemptState) = AttemptScreen(FLEET, "a62", state, {}, {}, {}, {}, {})

  @Composable private fun ReportPage(state: ReportState) = ReportScreen(FLEET, "r90", state, {}, {}, {}, {})

  @Test
  fun theTaskAndAttemptPagesFormatAReport() {
    for (page in listOf<@Composable () -> Unit>({ TaskPage(task) }, { AttemptPage(attempt) })) {
      val labels = read({ labels() }, page)
      assertEquals(emptyList<String>(), labels.filter { "**" in it || "`" in it || it.startsWith("- ") })
      assertTrue("$labels", "Three places" in labels && "ci.yaml floats" in labels)
    }
  }

  @Test
  fun aReportTitleHoldsNoLinkSoATapOpensTheReport() {
    val titled =
      report.copy(summary = "t41 waits on `docs/board.md` at https://example.com/x, see [notes](https://example.com/n)", body = "")
    val state =
      TaskState(
        detail = TaskDetail(task = info, pill = "running", unread = listOf(titled), reports = listOf(titled)),
        loading = false
      )
    assertEquals(listOf(0, 0), read({ links("t41 waits on") }) { TaskPage(state) })
  }

  @Test
  fun aDeliveredRowIsAWholeTouchTarget() {
    val height = read({ size(LINK).second }) { TaskPage(task) }
    assertTrue("$height", height >= 48f)
  }

  @Test
  fun theCopyButtonDoesNotCoverCode() {
    val line = "go test -race ./internal/board/... ./internal/state/... ./internal/cli/..."
    val (code, button) =
      read({ visible(line) to visible("Copy code") }) {
        MarkdownBody(markdown("```\n$line\n```"), FLEET) {}
      }
    assertTrue("$code $button", code.right <= button.left)
  }

  @Test
  fun eachPageMessageIsAnnouncedAsAHeading() {
    val pages =
      listOf<Pair<String, @Composable () -> Unit>>(
        "No longer paired" to { TaskPage(TaskState(unpaired = true, loading = false)) },
        "Couldn't read t40." to { TaskPage(TaskState(failed = true, loading = false)) },
        "gone" to { TaskPage(TaskState(refused = "gone", loading = false)) },
        "No longer paired" to { AttemptPage(AttemptState(unpaired = true, loading = false)) },
        "Couldn't read a62." to { AttemptPage(AttemptState(failed = true, loading = false)) },
        "gone" to { AttemptPage(AttemptState(refused = "gone", loading = false)) },
        "No longer paired" to { ReportPage(ReportState(unpaired = true, loading = false)) },
        "Couldn't read r90." to { ReportPage(ReportState(failed = true, loading = false)) },
        "gone" to { ReportPage(ReportState(refused = "gone", loading = false)) }
      )
    assertEquals(pages.map { listOf(it.first) }, pages.map { read({ announcedHeadings() }, it.second) })
  }
}
