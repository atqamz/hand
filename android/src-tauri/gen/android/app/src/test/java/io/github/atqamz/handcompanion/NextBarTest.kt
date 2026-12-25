package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Button
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import com.android.resources.ScreenOrientation
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val smallPhone =
  DeviceConfig.PIXEL_5.copy(screenHeight = 1280, screenWidth = 720, xdpi = 320, ydpi = 320, density = Density.XHIGH)

private val barDevices =
  listOf(
    "usual" to DeviceConfig.PIXEL_5,
    "usual large text" to DeviceConfig.PIXEL_5.copy(fontScale = 1.5f),
    "small" to smallPhone,
    "small large text" to smallPhone.copy(fontScale = 1.5f),
    "side" to DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1080, orientation = ScreenOrientation.LANDSCAPE)
  )

private val failed = entriesOf(listOf(Need("failure", "f1", "Flaky test", "FAILED", "fail", attempt = "a58"))).first()

private val limit = entriesOf(listOf(Need("limited", "s12", null, "LIMITED", "fail"))).first()

private val options =
  (1..6).map { ChoiceOption("$it", "Track release $it", "patch fixes arrive by themselves", "$it. Track release $it") }

private fun decision(status: String) =
  DecisionState(
    DecisionDetail(
      DecisionInfo(status, "Pin luvus to which version?", "", ""),
      DecisionTask("t40", "Pin the luvus version in CI"),
      "CI broke when luvus 0.15 changed the output of its session list.",
      options
    )
  )

private val keys = listOf(AskOption("1 Yes", listOf("1")), AskOption("2 No", listOf("2")))

private val reportBody =
  TaskReport(
    ref = "r91",
    task = "t40",
    attempt = "a62",
    status = "done",
    summary = "Cookie rename: done",
    body = "Cookie rename: done\n\nAll tests pass.",
    createdAt = "2026-11-11T11:48:00Z"
  )

private fun reportState(acked: Boolean) =
  ReportState(
    ReportDetail(
      reportBody.copy(
        ackedAt = if (acked) "2026-11-11T12:00:00Z" else "",
        ackedBy = if (acked) "phone (Pixel 8)" else ""
      ),
      TaskInfo(ref = "t40", title = "Pin the luvus version in CI")
    ),
    loading = false
  )

private val card =
  entriesOf(
    listOf(
      Need(
        "worker",
        "a61",
        "Bash: git push --force",
        "BLOCKED",
        "fail",
        attempt = "a61",
        excerpt = List(8) { "line $it of the command" }.joinToString("\n"),
        options = keys,
        keys = NeedKeys(keys, 6, "d", 2)
      )
    )
  ).first()

private val cardShown =
  FleetState(
    name = "atlas",
    waiting = 2,
    loaded = true,
    tab = Tab.Needs,
    entries = listOf(card, failed),
    open = card.key
  )

private val cardPressed =
  cardShown.copy(open = "", finished = card.key, pressed = mapOf(card.key to "Sent 1 · waiting…"))

class NextBarTest {
  private val frames = Frames()
  private var clock = 0L
  private val opened = mutableListOf<String>()
  private lateinit var view: View

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = smallPhone, snapshotHandler = frames)

  private var decided by mutableStateOf(decision("open"))
  private var report by mutableStateOf(reportState(false))
  private var offer by mutableStateOf<Offer?>(Offer(failed, 2))
  private var fleet by mutableStateOf(cardShown)

  private fun play(steps: List<Taps.() -> Unit>, content: @androidx.compose.runtime.Composable () -> Unit) {
    var frame = 0
    frames.onFrame = {
      if (frame % 3 == 2) steps.getOrNull(frame / 3)?.let { Taps(view).it() }
      frame++
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = steps.size * 300L + 300L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        content()
      }
    }
  }

  private fun decisionPage(steps: List<Taps.() -> Unit>) =
    play(steps) {
      DecisionScreen("d12", decided, {}, {}, {}, {}, {}) {
        PageNextBar(
          decided.detail?.decision?.status == "open",
          decided.answered,
          offer,
          { opened += "all" },
          { opened += it.key },
          { clock }
        )
      }
    }

  @Test
  fun nothingOnADecisionLiesWhereTheBarsButtonsAppear() {
    var before = emptyList<Rect>()
    var next = Rect.Zero
    var all = Rect.Zero
    decisionPage(
      listOf(
        {
          assertTrue("Next: Failed a58" !in labels())
          assertTrue("2 more need you" in labels())
          before = pressable()
          decided = decision("answered")
        },
        {
          next = target("Next: Failed a58")
          all = target("All needs")
          assertEquals(emptyList<String>(), undersized().filter { "Next" in it || "All needs" in it })
        }
      )
    )
    assertTrue("$before", before.size > 1 && !next.isEmpty && !all.isEmpty)
    assertEquals(emptyList<Any>(), before.filter { it.overlaps(next) || it.overlaps(all) })
    assertEquals(emptyList<String>(), opened)
  }

  @Test
  fun theBarTakesNoTapForHalfASecondAfterItOffersAnItem() {
    decisionPage(
      listOf(
        { decided = decision("answered") },
        {
          clock += 499
          tap("Next: Failed a58")
          tap("All needs")
          assertEquals(emptyList<String>(), opened)
          clock += 1
          tap("Next: Failed a58")
          offer = Offer(limit, 1)
        },
        {
          clock += 499
          tap("Next: Limited s12")
          assertTrue("1 more needs you" in labels())
          clock += 1
          tap("Next: Limited s12")
          tap("All needs")
        }
      )
    )
    assertEquals(listOf(failed.key, limit.key, "all"), opened)
  }

  @Test
  fun aPageThatOpensAlreadyAnsweredOffersNothing() {
    decided = decision("answered")
    var seen = emptyList<String>()
    decisionPage(listOf({ seen = labels() }))
    assertEquals(emptyList<String>(), seen.filter { "more need" in it || it.startsWith("Next:") })
  }

  @Test
  fun aReportMarksReadAndThenOffersTheNextItemAfterHalfASecond() {
    var before = emptyList<Rect>()
    var mark = Rect.Zero
    var next = Rect.Zero
    var all = Rect.Zero
    play(
      listOf(
        {
          assertTrue("2 more need you" in labels())
          assertTrue("Next: Failed a58" !in labels())
          before = pressable()
          mark = target("Mark read")
        },
        {
          tap("Mark read")
          report = reportState(true)
        },
        {
          next = target("Next: Failed a58")
          all = target("All needs")
          assertEquals(emptyList<String>(), undersized().filter { "Next" in it || "All needs" in it })
          clock += 499
          tap("Next: Failed a58")
          tap("All needs")
          assertEquals(emptyList<String>(), opened)
          clock += 1
          tap("Next: Failed a58")
        }
      )
    ) {
      ReportScreen("f000000000003", "r91", report, {}, {}, {}, {}) {
        PageNextBar(
          report.detail?.report?.ackedAt?.isEmpty() == true,
          !report.detail?.report?.ackedAt.isNullOrEmpty(),
          offer,
          { opened += "all" },
          { opened += it.key },
          { clock }
        )
      }
    }
    assertEquals(listOf(failed.key), opened)
    assertTrue("$mark", !before.isEmpty() && !mark.isEmpty && !next.isEmpty && !all.isEmpty)
    assertEquals(emptyList<Any>(), before.filter { it.overlaps(next) || it.overlaps(all) })
  }

  @Test
  fun theBarControlsFitEveryPhoneAndSayWhatTheyAre() {
    val problems = mutableListOf<String>()
    var serial = 0
    fun audit(case: String, dark: Boolean, want: List<String>, content: @androidx.compose.runtime.Composable () -> Unit) {
      lateinit var view: View
      frames.onFrame = {
        val taps = Taps(view)
        val labels = taps.labels()
        if ("more need" !in labels.joinToString("\n")) problems += "$case: no count in $labels"
        for (label in want) {
          if (label !in labels) {
            problems += "$case: no $label"
            continue
          }
          val (width, height) = taps.size(label)
          if (width < 48f || height < 48f) problems += "$case: $label is ${width}x$height"
          val rect = taps.target(label)
          val metrics = view.resources.displayMetrics
          if (rect.left < 0f || rect.top < 0f || rect.right > metrics.widthPixels || rect.bottom > metrics.heightPixels) {
            problems += "$case: $label outside $rect in ${metrics.widthPixels}x${metrics.heightPixels}"
          }
        }
        val small = taps.undersized().filter { "Next" in it || "All needs" in it }
        if (small.isNotEmpty()) problems += "$case: undersized $small"
      }
      paparazzi.snapshot("barAudit${serial++}") {
        HandTheme(dark) {
          view = LocalView.current
          content()
        }
      }
    }
    for ((label, device) in barDevices) {
      paparazzi.unsafeUpdateConfig(deviceConfig = device)
      for (dark in listOf(false, true)) {
        val look = "$label ${if (dark) "dark" else "light"}"
        val next = listOf("Next: Failed a58")
        audit("$look needs", dark, next) {
          FleetScreen(
            "f000000000003",
            cardPressed,
            {},
            {},
            {},
            {},
            {},
            {},
            {},
            {},
            { _, _ -> },
            {},
            {},
            onNext = {},
            elapsed = { 0 },
            chat = {}
          ) {}
        }
        audit("$look decision", dark, next + "All needs") {
          DecisionScreen("d12", decision("answered"), {}, {}, {}, {}, {}) {
            PageNextBar(true, true, Offer(failed, 2), {}, {}, { 0 })
          }
        }
        audit("$look report", dark, next + "All needs") {
          ReportScreen("f000000000003", "r91", reportState(true), {}, {}, {}, {}) {
            PageNextBar(true, true, Offer(failed, 2), {}, {}, { 0 })
          }
        }
      }
    }
    assertEquals("", problems.joinToString("\n"))
  }

  @Test
  fun bothBarsHideWhenNothingIsOffered() {
    var which by mutableStateOf(0)
    var full = 0f
    var needs = 0f
    var page = 0f
    var frame = 0
    frames.onFrame = {
      when (frame) {
        2 -> {
          full = Taps(view).size("probe").second
          which = 1
        }
        5 -> {
          needs = Taps(view).size("probe").second
          which = 2
        }
        8 -> page = Taps(view).size("probe").second
      }
      frame++
      Snapshot.sendApplyNotifications()
    }
    paparazzi.gif(start = 0L, end = 1_200L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        Column(Modifier.fillMaxSize()) {
          Button({}, Modifier.fillMaxWidth().weight(1f)) { Text("probe") }
          if (which == 1) NextBar("x", null, {}, { 0 })
          if (which == 2) PageNextBar(true, true, null, {}, {}, { 0 })
        }
      }
    }
    assertEquals("Needs bar leaves space", full, needs, 0.5f)
    assertEquals("Page bar leaves space", full, page, 0.5f)
  }

  @Test
  fun theNeedsBarRestartsItsPauseWhenTheCardIsPressedLater() {
    clock = 0
    play(
      listOf(
        { clock = 5_000 },
        { fleet = cardPressed },
        {
          clock = 5_499
          tap("Next: Failed a58")
          assertEquals(emptyList<String>(), opened)
          clock = 5_500
          tap("Next: Failed a58")
        }
      )
    ) {
      FleetScreen(
        "f000000000003",
        fleet,
        {},
        {},
        {},
        {},
        {},
        {},
        {},
        {},
        { _, _ -> },
        {},
        {},
        onNext = { opened += it.key },
        elapsed = { clock },
        chat = {}
      ) {}
    }
    assertEquals(listOf(failed.key), opened)
  }

  @Test
  fun noKeyOfACardLiesWhereTheNeedsBarsButtonAppears() {
    var before = emptyList<Rect>()
    var next = Rect.Zero
    play(
      listOf(
        {
          assertTrue("Next: Failed a58" !in labels())
          assertTrue("1 more needs you" in labels())
          scroll(10_000f)
        },
        {
          before = pressable()
          fleet = cardPressed
        },
        {
          next = target("Next: Failed a58")
          clock += 499
          tap("Next: Failed a58")
          assertEquals(emptyList<String>(), opened)
          clock += 1
          tap("Next: Failed a58")
        }
      )
    ) {
      FleetScreen(
        "f000000000003",
        fleet,
        {},
        {},
        {},
        {},
        {},
        {},
        {},
        {},
        { _, _ -> },
        {},
        {},
        onNext = { opened += it.key },
        elapsed = { clock },
        chat = {}
      ) {}
    }
    assertEquals(listOf(failed.key), opened)
    assertTrue("$before", before.isNotEmpty() && !next.isEmpty)
    assertEquals(emptyList<Any>(), before.filter { it.overlaps(next) })
  }
}
