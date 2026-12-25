package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val smallPhone =
  DeviceConfig.PIXEL_5.copy(screenHeight = 1280, screenWidth = 720, xdpi = 320, ydpi = 320, density = Density.XHIGH)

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
    var before = emptyList<androidx.compose.ui.geometry.Rect>()
    var next = androidx.compose.ui.geometry.Rect.Zero
    var all = androidx.compose.ui.geometry.Rect.Zero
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
  fun noKeyOfACardLiesWhereTheNeedsBarsButtonAppears() {
    var before = emptyList<androidx.compose.ui.geometry.Rect>()
    var next = androidx.compose.ui.geometry.Rect.Zero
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
