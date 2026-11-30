package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val DIGEST = "f8c722e0710879ae811b2fe7ad0c8ba0"

private val screen =
  "Run git push --force origin fix-arm64?\n❯ 1. Yes\n  2. Yes, and don't ask again\n  3. No, tell codex what to do"

private val workerKeys =
  NeedKeys(
    listOf(
      AskOption("1 Yes", listOf("1")),
      AskOption("2 Yes, always", listOf("2")),
      AskOption("3 No", listOf("3"))
    ),
    6,
    DIGEST,
    0
  )

private val blockedNeed =
  Need("blocked", "s3", "Bash: rm -f \$r/\$f · proceed?", "BLOCKED", "fail", excerpt = screen)

private val workerNeed =
  Need(
    "worker",
    "a61",
    "Bash: git push --force · proceed?",
    "BLOCKED",
    "fail",
    task = "t39",
    attempt = "a61",
    attemptMeta = NeedAttempt("codex"),
    excerpt = screen,
    keys = workerKeys
  )

private val decisionNeed =
  Need("decision", "d12", "Pin the parser to which version?", "DECISION", "wait", "t40", createdAt = "2026-11-01T11:40:00Z")

private val reportNeed =
  Need("report", "r91", "Cookie rename: done", "REPORT", "neutral", "t41", createdAt = "2026-11-01T11:48:00Z", report = "r91")

private fun queue(open: String?, vararg needs: Need) =
  FleetState(
    name = "atlas",
    pill = Badge("blocked", Tone.Fail),
    waiting = needs.size,
    tone = Tone.Fail,
    loaded = true,
    tab = Tab.Needs,
    bands = bands(needs.toList()),
    supervisor = Supervisor("s3", "claude", "opus", "high", "running", true, 0, false, blocked = true, keys = Keys(7, DIGEST, 0)),
    open = open
  )

private class Stepped {
  val steps = mutableListOf<Int>()
  var tasks = 0
}

private val choices =
  listOf(
    ChoiceOption("1", "Pin 0.14.2", "reproducible builds", "1. Pin 0.14.2", recommended = true),
    ChoiceOption("2", "Track 0.14.x", "", "2. Track 0.14.x")
  )

private val picking =
  DecisionState(
    DecisionDetail(
      DecisionInfo("open", "Pin the parser to which version?", "", "", "2026-11-01T11:40:00Z"),
      DecisionTask("t40", "Pin the parser"),
      "Pick one.",
      choices
    ),
    picked = "2"
  )

class NeedsTriageScreenTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2400), snapshotHandler = frames)

  private fun shown(
    state: FleetState,
    choice: @androidx.compose.runtime.Composable (String) -> Unit = {},
    act: Taps.(Stepped) -> Unit
  ): Stepped {
    val taken = Stepped()
    lateinit var view: View
    frames.onFrame = { Taps(view).act(taken) }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen(
          "f000000000003",
          state,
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
          onStep = { taken.steps += it },
          chat = {},
          choice = choice
        )
      }
    }
    return taken
  }

  @Test
  fun everyKeyIsAFullWidthRowOfAtLeast48dp() {
    shown(queue(null, blockedNeed)) {
      val sizes = listOf("enter", "esc", "up", "down", "1", "2", "3").map { size(it) }
      assertTrue(sizes.all { it.second >= 48f })
      assertEquals(1, sizes.map { it.first }.toSet().size)
      assertTrue(sizes.first().first > 280f)
    }
  }

  @Test
  fun aWorkersOptionsAndItsOpenLinkAreAtLeast48dp() {
    shown(queue(null, workerNeed)) {
      listOf("1 Yes", "2 Yes, always", "3 No", "Open a61").forEach {
        assertTrue(it, size(it).second >= 48f)
      }
    }
  }

  @Test
  fun theMisreadToggleAndTheOpenCardsHeaderAreAtLeast48dp() {
    shown(queue(null, blockedNeed)) {
      assertTrue(size("Screen misread?").second >= 48f)
      assertTrue(size("Bash: rm -f \$r/\$f · proceed?").second >= 48f)
    }
  }

  @Test
  fun theRevealedMisreadButtonIsAtLeast48dp() {
    var height = 0f
    var frame = 0
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      when (frame++) {
        0 -> taps.tap("Screen misread?")
        else -> if ("Type queued messages anyway" in taps.labels()) height = taps.size("Type queued messages anyway").second
      }
    }
    paparazzi.gif(start = 0L, end = 100L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen("f000000000003", queue(null, blockedNeed), {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, chat = {}, choice = {})
      }
    }
    assertTrue("height $height", height >= 48f)
  }

  @Test
  fun collapsedNeedRowsAreAtLeast48dp() {
    shown(queue("", blockedNeed, workerNeed, decisionNeed)) {
      listOf("Bash: rm -f \$r/\$f · proceed?", "Bash: git push --force · proceed?", "Pin the parser to which version?")
        .forEach { assertTrue(it, size(it).second >= 48f) }
    }
  }

  @Test
  fun theTriageHeadReadsTheTicketAndItsButtonsAreAtLeast48dp() {
    shown(queue(null, blockedNeed, reportNeed, workerNeed)) {
      assertTrue("Ticket 1 of 2" in labels())
      listOf("Previous", "Next", "Show tasks").forEach { assertTrue(it, size(it).second >= 48f) }
    }
  }

  @Test
  fun theButtonsNameTheirActionAndWhereTheyGo() {
    shown(queue("worker:a61", blockedNeed, workerNeed, decisionNeed)) {
      assertTrue("Ticket 2 of 3" in labels())
      assertTrue("Previous ticket, 1 of 3" in labels())
      assertTrue("Next ticket, 3 of 3" in labels())
    }
  }

  @Test
  fun previousIsOffOnTheFirstTicketAndNextOnTheLast() {
    shown(queue(null, blockedNeed, workerNeed)) {
      assertTrue(disabled("Previous"))
      assertFalse(disabled("Next"))
      assertFalse(disabled("Show tasks"))
      assertTrue("No previous ticket, this is ticket 1 of 2" in labels())
    }
    shown(queue("worker:a61", blockedNeed, workerNeed)) {
      assertFalse(disabled("Previous"))
      assertTrue(disabled("Next"))
      assertTrue("No next ticket, this is ticket 2 of 2" in labels())
    }
  }

  @Test
  fun theButtonsStepOneWayOrTheOtherAndNothingElse() {
    val taken =
      shown(queue("worker:a61", blockedNeed, workerNeed, decisionNeed)) {
        tap("Previous")
        tap("Next")
      }
    assertEquals(listOf(-1, 1), taken.steps)
  }

  @Test
  fun noTicketHeadWhenNothingIsOpenOrNothingOpens() {
    shown(queue("", blockedNeed, workerNeed)) { assertFalse(labels().any { it.startsWith("Ticket ") }) }
    shown(queue(null, reportNeed)) { assertFalse("Next" in labels()) }
  }

  @Test
  fun showTasksOpensTheTasksTab() {
    val tabs = mutableListOf<Tab>()
    lateinit var view: View
    frames.onFrame = { Taps(view).tap("Show tasks") }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen(
          "f000000000003",
          queue(null, blockedNeed),
          {},
          {},
          { tabs += it },
          {},
          {},
          {},
          {},
          {},
          { _, _ -> },
          {},
          {},
          chat = {},
          choice = {}
        )
      }
    }
    assertEquals(listOf(Tab.Tasks), tabs)
  }

  @Test
  fun aDecisionsOptionsAndItsButtonsAreAtLeast48dp() {
    shown(
      queue("decision:d12", decisionNeed),
      { ChoiceForm("d12", picking, {}, {}, {}, {}) {} }
    ) {
      listOf("Pin 0.14.2", "Track 0.14.x", "Send answer", "Open d12").forEach {
        assertTrue(it, size(it).second >= 48f)
      }
    }
  }
}

private fun failureOf(kind: String, word: String, ref: String?, title: String?, attempt: String? = null) =
  Need(kind, ref, title, word, "fail", attempt?.let { "t39" }, attempt = attempt, attemptMeta = attempt?.let { NeedAttempt("codex") })

private val otherNeeds =
  listOf(
    reportNeed,
    failureOf("failure", "FAILED", "a62", "Flaky test in the nightly pipeline", "a62"),
    failureOf("resume", "INTERRUPTED", "s2", "The supervisor stopped unexpectedly"),
    failureOf("limited", "LIMITED", "s2", null),
    failureOf("nosup", "NO SUPERVISOR", null, "Work is waiting for a supervisor"),
    failureOf("stalled", "STALLED", "s2", "Supervisor idle with 2 inbox tasks"),
    failureOf("quiet", "QUIET", "a8", "Its turn ended without a report", "a8"),
    failureOf("artifacts", "OLD FILES", null, "3 old files in reports/ and shots/")
  )

private val asked =
  Supervisor(
    "s3",
    "claude",
    "opus",
    "high",
    "running",
    true,
    0,
    false,
    blocked = true,
    keys = Keys(7, DIGEST, 0),
    ask = Ask("Run it?", listOf(AskOption("Yes", listOf("1")), AskOption("No, tell it what to do", listOf("3"))))
  )

class NeedsTouchTargetsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 3200), snapshotHandler = frames)

  private fun audit(state: FleetState): List<String> {
    var found: List<String>? = null
    lateinit var view: View
    frames.onFrame = { found = Taps(view).undersized() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen("f000000000003", state, {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, chat = {}, choice = {})
      }
    }
    return checkNotNull(found)
  }

  @Test
  fun everyOtherNeedKindsRowIsAtLeast48dp() {
    assertEquals(emptyList<String>(), audit(queue("", *otherNeeds.toTypedArray())))
  }

  @Test
  fun aBlockedCardWithAnAskAndABusyWorkerCardAreAtLeast48dp() {
    val ask = queue("blocked:s3", blockedNeed, workerNeed).copy(supervisor = asked)
    assertEquals(emptyList<String>(), audit(ask))
    assertEquals(emptyList<String>(), audit(ask.copy(pressing = setOf("blocked:s3"))))
    assertEquals(
      emptyList<String>(),
      audit(queue("worker:a61", blockedNeed, workerNeed).copy(pressing = setOf("worker:a61"), pressed = mapOf("worker:a61" to "Sent 1")))
    )
  }

  private fun auditDecision(state: DecisionState): List<String> {
    var found: List<String>? = null
    lateinit var view: View
    frames.onFrame = { found = Taps(view).undersized() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        DecisionScreen("d12", state, {}, {}, {}, {}, {})
      }
    }
    return checkNotNull(found)
  }

  @Test
  fun theDecisionScreenIsAtLeast48dpOpenSendingAnsweredAndFailed() {
    val detail = checkNotNull(picking.detail)
    val answered = detail.copy(decision = detail.decision.copy(status = "answered", answer = "2. Track 0.14.x"))
    listOf(
      picking,
      picking.copy(sending = true),
      picking.copy(message = "Could not send."),
      DecisionState(answered, message = "d12 is already answered."),
      DecisionState(failed = true),
      DecisionState(unpaired = true)
    ).forEach { assertEquals(emptyList<String>(), auditDecision(it)) }
  }

  @Test
  fun theBandsRetryButtonIsAtLeast48dp() {
    assertEquals(emptyList<String>(), audit(queue("", blockedNeed).copy(band = Band("Can't reach 4d92…6ed6 since 12:41"))))
  }
}

class NeedsTriageLargeFontTest {
  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2800, fontScale = 2f))

  @Test
  fun largeFontLight() =
    paparazzi.snapshot {
      HandTheme(false) {
        FleetScreen(
          "f000000000003",
          queue("worker:a61", blockedNeed, workerNeed, decisionNeed),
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
          chat = {}
        ) {}
      }
    }
}
