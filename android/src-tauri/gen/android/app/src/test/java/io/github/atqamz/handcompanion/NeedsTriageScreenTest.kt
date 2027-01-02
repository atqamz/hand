package io.github.atqamz.handcompanion

import android.view.MotionEvent
import android.view.View
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.geometry.Offset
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
    entries = entriesOf(needs.toList()),
    supervisor = Supervisor("s3", "claude", "opus", "high", "running", true, 0, false, blocked = true, keys = Keys(7, DIGEST, 0)),
    open = open
  )

private class Stepped {
  val steps = mutableListOf<Int>()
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
  fun theFixedKeysAreAGridOfDigitsThenEscAndArrowsThenAFullWidthEnter() {
    shown(queue(null, blockedNeed)) {
      val lines = listOf(listOf("1", "2", "3"), listOf("esc", "up", "down"), listOf("enter"))
      lines.forEach { line ->
        assertEquals(line.toString(), 1, line.map { target(it).top }.toSet().size)
        assertEquals(line.map { target(it).left }.sorted(), line.map { target(it).left })
        line.forEach { assertTrue(it, size(it).second >= 48f && size(it).first >= 48f) }
      }
      assertEquals(lines.map { target(it.first()).top }.sorted(), lines.map { target(it.first()).top })
      assertTrue(size("enter").first > 280f)
    }
  }

  @Test
  fun everyAnswerKeyIsAFullWidthLineOfItsOwn() {
    shown(queue(null, workerNeed)) {
      val labels = workerKeys.options.map { it.label }
      assertEquals(labels.size, labels.map { target(it).top }.toSet().size)
      labels.forEach { assertTrue(it, size(it).first > 280f && size(it).second >= 48f) }
    }
  }

  @Test
  fun theOpenCardStandsAboveEveryOtherItemAndNoneIsListedTwice() {
    shown(queue("worker:a61", reportNeed, blockedNeed, workerNeed, decisionNeed)) {
      val card = rect("Open a61").top
      listOf("Report · Cookie rename: done", "Blocked · Bash: rm -f", "Decision · Pin the parser").forEach {
        assertTrue(it, rect(it).top > card)
      }
      assertEquals(1, labels().count { it == "Blocked · Bash: git push --force · proceed?" })
    }
  }

  @Test
  fun theCountdownStandsInTheOpenCardsHeader() {
    shown(queue(null, blockedNeed, workerNeed).copy(left = "1:59")) {
      assertTrue(labels().any { it.endsWith("s3 · claude opus high · denies itself in 1:59") })
      assertTrue(rect("s3 · claude opus high").top < rect("Run git push").top)
    }
  }

  @Test
  fun aTitleThatStartsWithItsWordDoesNotSayItTwice() {
    val none = Need("nosup", "n1", "No supervisor is running", "NO SUPERVISOR", "wait")
    val reporting = Need("report", "r92", "Reporting is slow", "REPORT", "neutral", report = "r92")
    shown(queue("", none, reporting)) {
      assertTrue(labels().toString(), "No supervisor is running" in labels())
      assertTrue(labels().toString(), "Report · Reporting is slow" in labels())
    }
  }

  @Test
  fun theOtherItemsRowsOpenNothingButThemselves() {
    val toggled = mutableListOf<String>()
    val pressed = mutableListOf<String>()
    val reports = mutableListOf<String>()
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      taps.tap("Blocked · Bash: git push --force · proceed?")
      taps.tap("Decision · Pin the parser to which version?")
      taps.tap("Report · Cookie rename: done")
    }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen(
          "f000000000003",
          queue(null, blockedNeed, workerNeed, decisionNeed, reportNeed),
          {},
          {},
          {},
          { toggled += it },
          { reports += it },
          {},
          {},
          {},
          { drawn, _ -> pressed += drawn.entry },
          {},
          {},
          chat = {},
          choice = {}
        )
      }
    }
    assertEquals(listOf("worker:a61", "decision:d12"), toggled)
    assertEquals(listOf("r91"), reports)
    assertTrue(pressed.isEmpty())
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
      assertTrue(size("Blocked · Bash: rm -f \$r/\$f · proceed?").second >= 48f)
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
      listOf(
        "Blocked · Bash: rm -f \$r/\$f · proceed?",
        "Blocked · Bash: git push --force · proceed?",
        "Decision · Pin the parser to which version?"
      )
        .forEach { assertTrue(it, size(it).second >= 48f) }
    }
  }

  @Test
  fun theHeadReadsThePlaceAndItsArrowsAreAtLeast48dp() {
    shown(queue(null, blockedNeed, reportNeed, workerNeed)) {
      assertTrue("1 of 2" in labels())
      assertFalse("Show tasks" in labels())
      listOf("No previous ticket, this is ticket 1 of 2", "Next ticket, 2 of 2").forEach {
        assertTrue(it, size(it).first >= 48f && size(it).second >= 48f)
      }
    }
  }

  @Test
  fun theArrowsNameTheirActionAndWhereTheyGo() {
    shown(queue("worker:a61", blockedNeed, workerNeed, decisionNeed)) {
      assertTrue("2 of 3" in labels())
      assertTrue("Previous ticket, 1 of 3" in labels())
      assertTrue("Next ticket, 3 of 3" in labels())
    }
  }

  @Test
  fun previousIsOffOnTheFirstTicketAndNextOnTheLast() {
    shown(queue(null, blockedNeed, workerNeed)) {
      assertTrue(disabled("No previous ticket, this is ticket 1 of 2"))
      assertFalse(disabled("Next ticket, 2 of 2"))
    }
    shown(queue("worker:a61", blockedNeed, workerNeed)) {
      assertFalse(disabled("Previous ticket, 1 of 2"))
      assertTrue(disabled("No next ticket, this is ticket 2 of 2"))
    }
  }

  @Test
  fun theArrowsStepOneWayOrTheOtherAndNothingElse() {
    val taken =
      shown(queue("worker:a61", blockedNeed, workerNeed, decisionNeed)) {
        tap("Previous ticket, 1 of 3")
        tap("Next ticket, 3 of 3")
      }
    assertEquals(listOf(-1, 1), taken.steps)
  }

  @Test
  fun oneWaitingCardHasNoArrowsAndTheSameHeadHeight() {
    var alone = 0f
    var two = 0f
    shown(queue(null, blockedNeed)) {
      assertTrue("1 of 1" in labels())
      assertFalse(labels().any { "previous" in it.lowercase() || "next" in it.lowercase() })
      alone = rect("Blocked · Bash").top
    }
    shown(queue(null, blockedNeed, workerNeed)) { two = rect("Blocked · Bash").top }
    assertEquals(two, alone)
  }

  @Test
  fun noHeadWhenNothingIsOpenOrNothingOpens() {
    shown(queue("", blockedNeed, workerNeed)) { assertFalse(labels().any { it.endsWith(" of 2") }) }
    shown(queue(null, reportNeed)) { assertFalse(labels().any { it.endsWith(" of 1") }) }
  }

  @Test
  fun aLimitLineMovesNoKeyOfTheOpenCard() {
    val limit = "codex is at its usage limit, resets at 15:30 · a3"
    listOf(blockedNeed to "enter", workerNeed to "1 Yes").forEach { (need, key) ->
      var without = 0f
      shown(queue(null, need)) { without = target(key).top }
      shown(queue(null, need).copy(limits = listOf(limit))) {
        assertEquals(key, without, target(key).top)
        assertTrue(limit in labels())
      }
    }
  }

  @Test
  fun theOpenCardsTitleIsAHeading() {
    shown(queue(null, blockedNeed, workerNeed)) {
      assertTrue(heading("Blocked · Bash: rm -f \$r/\$f · proceed?"))
      assertFalse(heading("Blocked · Bash: git push --force · proceed?"))
    }
  }

  @Test
  fun onlyACardWithAScreenShowsACountdown() {
    shown(queue("decision:d12", decisionNeed).copy(left = "1:59")) {
      assertFalse(labels().any { "denies itself" in it })
    }
  }

  private fun tapped(state: FleetState, open: Boolean, vararg labels: String): List<String> {
    val fired = mutableListOf<String>()
    var next = 0
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      if (next < labels.size && labels[next] in taps.labels()) taps.tap(labels[next++])
    }
    paparazzi.gif(start = 0L, end = 600L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen(
          "f000000000003",
          state,
          {},
          {},
          { fired += it.name },
          {},
          {},
          {},
          {},
          {},
          { drawn, keys -> fired += "${drawn.entry} ${keys.joinToString(" ")}" },
          { fired += "force" },
          {},
          onControl = { fired += it.label },
          act = { if (open) it() },
          chat = {},
          choice = {}
        )
      }
    }
    assertEquals(labels.joinToString(), labels.size, next)
    return fired
  }

  private var clock = 0L

  private fun touch(view: View, action: Int, at: Offset, millis: Long) {
    val event = MotionEvent.obtain(1_000, millis, action, at.x, at.y, 0)
    view.dispatchTouchEvent(event)
    event.recycle()
  }

  private fun held(before: FleetState, after: FleetState, label: String, first: String? = null): List<String> {
    val fired = mutableListOf<String>()
    var state by mutableStateOf(before)
    var frame = 0
    var down: Pair<Offset, Int>? = null
    var opened = first == null
    var redrawn = false
    var released = false
    lateinit var view: View
    frames.onFrame = {
      frame++
      val taps = Taps(view)
      val held = down
      if (!opened) {
        if (first in taps.labels()) {
          taps.tap(first.orEmpty())
          Snapshot.sendApplyNotifications()
          opened = true
        }
      } else if (held == null) {
        if (label in taps.labels()) {
          val at = taps.target(label).center
          touch(view, MotionEvent.ACTION_DOWN, at, 1_000)
          down = at to frame
        }
      } else if (frame == held.second + 2) {
        state = after
        Snapshot.sendApplyNotifications()
      } else if (frame == held.second + 5) {
        assertTrue("$label: the new state was drawn before the finger lifted", redrawn)
        touch(view, MotionEvent.ACTION_UP, held.first, 1_300)
        released = true
      }
    }
    clock += 10_000
    paparazzi.gif(start = clock, end = clock + 1_500L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        val drawnState = state
        SideEffect { if (drawnState === after) redrawn = true }
        FleetScreen(
          "f000000000003",
          state,
          {},
          {},
          { fired += it.name },
          {},
          {},
          {},
          {},
          {},
          { drawn, keys -> fired += "${drawn.ref} ${drawn.keys?.revision} ${keys.joinToString(" ")}" },
          { fired += "force ${it.ref} ${it.keys?.revision}" },
          {},
          onControl = { fired += it.label },
          onSupervisor = { drawn, action ->
            fired += drawn.ref.orEmpty()
            action()
          },
          chat = {},
          choice = {}
        )
      }
    }
    assertTrue("$label: the finger lifted", released)
    return fired
  }

  @Test
  fun aPressSendsWhatWasDrawnWhenTheFingerWentDown() {
    val blocked = queue(null, blockedNeed)
    val s3 = blocked.supervisor!!
    val moved = blocked.copy(supervisor = s3.copy(keys = Keys(8, "moved", 0)))
    val asked = blocked.copy(supervisor = s3.copy(ask = Ask("Proceed?", listOf(AskOption("Yes", listOf("1"))))))
    val askedAgain =
      moved.copy(supervisor = s3.copy(keys = Keys(8, "moved", 0), ask = Ask("Delete?", listOf(AskOption("Yes", listOf("9"))))))
    val nextKeys = workerKeys.copy(options = listOf(AskOption("1 Yes", listOf("9"))), revision = 7)
    val stalled = queue(null, Need("stalled", "s3", "Supervisor is quiet", "STALLED", "wait"))
    val limited = queue(null, Need("limited", "s3", "Usage limit", "LIMITED", "wait"))
    val resume = queue(null, Need("resume", "s3", "Supervisor stopped", "RESUME", "wait"))
      .copy(supervisor = s3.copy(status = "interrupted", live = false, resumable = true, blocked = false, keys = null))
    fun next(state: FleetState) = state.copy(supervisor = state.supervisor!!.copy(ref = "s4"))

    assertEquals("a fixed key", listOf("s3 7 2"), held(blocked, moved, "2"))
    assertEquals("an option", listOf("s3 7 1"), held(asked, askedAgain, "Yes"))
    assertEquals(
      "a worker's key",
      listOf("a61 6 1"),
      held(queue(null, workerNeed), queue(null, workerNeed.copy(keys = nextKeys)), "1 Yes")
    )
    assertEquals(
      "a forced type",
      listOf("force s3 7"),
      held(blocked, moved, "Type queued messages anyway", "Screen misread?")
    )
    assertEquals("Interrupt", listOf("s3", "Interrupt"), held(stalled, next(stalled), "Interrupt"))
    assertEquals(
      "Message the supervisor",
      listOf("s3", "Chat"),
      held(stalled, next(stalled), "Message the supervisor")
    )
    assertEquals("Switch model", listOf("s3", "Chat"), held(limited, next(limited), "Switch model"))
    assertEquals(
      "Resume where Start new now stands",
      listOf("s3", "Resume"),
      held(resume, next(resume).let { it.copy(supervisor = it.supervisor!!.copy(resumable = false)) }, "Resume")
    )
  }

  @Test
  fun aKeyPressNamesTheCardItStandsOn() {
    assertEquals(
      listOf("blocked:s3 1", "blocked:s3 enter"),
      tapped(queue(null, blockedNeed, workerNeed), true, "1", "enter")
    )
    assertEquals(listOf("worker:a61 1"), tapped(queue("worker:a61", blockedNeed, workerNeed), true, "1 Yes"))
  }

  @Test
  fun everyOtherControlOfAnOpenCardThatActsAsksFirst() {
    val gone = Supervisor("s3", "claude", "opus", "high", "interrupted", false, 0, true)
    val cases =
      listOf(
        Triple(queue(null, blockedNeed), listOf("Screen misread?", "Type queued messages anyway"), listOf("force")),
        Triple(
          queue(null, failureOf("stalled", "STALLED", "s3", "Supervisor idle")),
          listOf("Interrupt", "Message the supervisor"),
          listOf("Interrupt", "Chat")
        ),
        Triple(queue(null, failureOf("limited", "LIMITED", "s3", null)), listOf("Switch model"), listOf("Chat")),
        Triple(
          queue(null, failureOf("resume", "INTERRUPTED", "s3", "The supervisor stopped")).copy(supervisor = gone),
          listOf("Resume", "Start new"),
          listOf("Resume", "Start new")
        )
      )
    cases.forEach { (state, labels, sends) ->
      assertEquals(emptyList<String>(), tapped(state, false, *labels.toTypedArray()))
      assertEquals(sends, tapped(state, true, *labels.toTypedArray()))
    }
  }

  @Test
  fun openingACardScrollsBackToTheTop() {
    val needs = (1..40).map { workerNeed.copy(ref = "a$it", attempt = "a$it", title = "Push $it") }
    var state by mutableStateOf(queue("", *needs.toTypedArray()))
    var frame = 0
    var scrolled = false
    var seen = false
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      when (frame++) {
        1 -> taps.scroll(3000f)
        12 -> {
          scrolled = "Blocked · Push 1" !in taps.labels()
          state = state.copy(open = "worker:a30")
          Snapshot.sendApplyNotifications()
        }
        19 -> seen = "Open a30" in taps.labels()
      }
    }
    paparazzi.gif(start = 0L, end = 2000L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        FleetScreen("f000000000003", state, {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, chat = {}, choice = {})
      }
    }
    assertTrue("the list did not scroll", scrolled)
    assertTrue("the opened card is not on the screen", seen)
  }

  @Test
  fun aDecisionsOptionsAndItsButtonsAreAtLeast48dp() {
    shown(
      queue("decision:d12", decisionNeed),
      { ChoiceForm("d12", picking, {}, {}, {}, {}) {} }
    ) {
      listOf("Pin 0.14.2", "Track 0.14.x", "Send: Track 0.14.x", "Open d12").forEach {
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
