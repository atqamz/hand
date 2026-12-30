package io.github.atqamz.handcompanion

import java.time.Instant
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val FLEET = "f000000000003"

private fun need(kind: String, word: String, tone: String, extra: String = "") =
  """{"kind":"$kind","ref":"${kind.first()}1","word":"$word","tone":"$tone"$extra}"""

private val blocked = need("blocked", "BLOCKED", "fail")
private val worker = need("worker", "BLOCKED", "fail")
private val limited = need("limited", "LIMITED", "fail")
private val failure = need("failure", "FAILED", "fail", ""","title":"Flaky test"""")
private val decision = need("decision", "DECISION", "wait", ""","title":"Pin it?"""")
private val report =
  need("report", "REPORT", "neutral", ""","title":"Done","report":"r1","excerpt":"All tests pass."""")
private val another = report.replace("r1", "r2")
private val blocked2 = blocked.replace("b1", "b2")

private fun status(
  items: List<String>,
  pill: String = "failing",
  agentState: String = "idle",
  cleared: String? = null,
  summary: String? = null,
  more: Int = 0,
  supervisor: String? = null,
  hint: String = ""
): Raw {
  val clear = if (cleared == null) "" else """"cleared":"$cleared","summary":"$summary","""
  val needs =
    """{"waiting":${items.size},"more":$more,$clear"worst_count":${items.size},"items":[${items.joinToString(",")}]}"""
  val guard = supervisor?.let { """"supervisor":$it,""" }.orEmpty()
  return Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":{""" +
      guard +
      """"agent_state":"$agentState","composer_hint":"$hint","pill":"$pill","line":"$pill",""" +
      """"gauge":{"text":"","level":"","pct":0},"compactions":0,"needs":$needs,""" +
      """"tasks":{"active":0,"inbox":0,"done":0,"abandoned":0},"projects":1}}"""
  )
}

private const val DIGEST = "f8c722e0710879ae811b2fe7ad0c8ba0"

private fun supervisor(revision: Long = 7, pressed: Long = 0): String =
  """{"ref":"s1","harness":"claude","model":"sonnet","effort":"low","status":"running","live":true,""" +
    """"pending":0,"resumable":false,"blocked":true,"keys":{"revision":$revision,"digest":"$DIGEST","pressed":$pressed}}"""

private fun blockedNeed(deny: String? = null): String =
  """{"kind":"blocked","ref":"s1","title":"Allow Bash?","word":"BLOCKED","tone":"fail",""" +
    """"excerpt":"Bash command\n   rm -f x"""" +
    (deny?.let { ""","deny_at":"$it"""" } ?: "") +
    "}"

private fun workerNeed(digest: String = DIGEST, deny: String? = null, ref: String = "a1"): String =
  """{"kind":"worker","ref":"$ref","attempt":"$ref","task":"t9","title":"Bash: git push --force","word":"BLOCKED",""" +
    """"tone":"fail","attempt_meta":{"harness":"codex"},""" +
    """"excerpt":"Run git push?\n1. Yes\n2. No",""" +
    (deny?.let { """"deny_at":"$it",""" } ?: "") +
    """"options":[{"label":"1 Yes","keys":["1"]},{"label":"2 No","keys":["2"]}],""" +
    """"keys":{"options":[{"label":"1 Yes","keys":["1"]},{"label":"2 No","keys":["2"]}],""" +
    """"revision":6,"digest":"$digest","pressed":2}}"""

private fun refused(status: Int, code: String, message: String = "no") =
  Raw(status, """{"error":{"code":"$code","message":"$message"}}""")

private fun task(
  ref: String,
  state: String,
  title: String = "Task $ref",
  parent: String? = null,
  waits: String? = null
): String =
  buildString {
    append("""{"ref":"$ref","title":"$title","state":"$state"""")
    if (parent != null) append(""","parent":"$parent"""")
    if (waits != null) append(""","waits":$waits""")
    append("}")
  }

private fun group(name: String, count: Int, rows: List<String>): String =
  """{"name":"$name","count":$count,"tasks":[${rows.joinToString(",")}]}"""

private const val TASK_WAITS = """{"due":"2026-11-14T09:00:00Z","note":"the laptop is away"}"""

private fun finishedRows(extra: Boolean): List<String> =
  listOf(
    task("t38", "passing"),
    task("t37", "passing"),
    task("t35", "idle"),
    task("t33", "passing"),
    task("t32", "idle")
  ) + if (extra) listOf(task("t31", "passing"), task("t30", "idle")) else emptyList()

private fun tasksData(all: Boolean = false, hidden: Int = 0): Raw {
  val finished =
    if (all) {
      listOf(
        group("Done", 5, finishedRows(true).take(5)),
        group("Abandoned", 2, finishedRows(true).drop(5))
      )
    } else {
      listOf(group("Finished", 7, finishedRows(false)))
    }
  val groups =
    listOf(
      group("Active", 3, listOf(task("t41", "running"), task("t40", "waiting"), task("t39", "failing"))),
      group("Inbox", 2, listOf(task("t43", "idle"), task("t44", "idle", waits = TASK_WAITS)))
    ) + finished
  return Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":{"all":$all,""" +
      """"hidden":$hidden,"finished_count":7,"groups":[${groups.joinToString(",")}]}}"""
  )
}

private fun parsed(item: String) = Json.decodeFromString(Need.serializer(), item)

private class Board(
  var statusAnswer: () -> Raw,
  var ackAnswer: () -> Raw = { Raw(200, "{}") },
  var keysAnswer: () -> Raw = { statusAnswer() },
  var forceAnswer: () -> Raw = { statusAnswer() },
  var controlAnswer: (String) -> Raw = { statusAnswer() },
  var tasksAnswer: (Boolean) -> Raw = { all -> tasksData(all = all) },
  private val gate: CompletableDeferred<Unit>? = null,
  private val rejectAccount: Boolean = false
) : Transport {
  val calls = mutableListOf<String>()
  val posts = mutableListOf<Pair<String, String?>>()

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    if (post) posts += path to body
    return when {
      path.startsWith("/api/v1/status") -> statusAnswer()
      path == "/api/v1/tasks" -> tasksAnswer(false)
      path == "/api/v1/tasks?all=1" -> tasksAnswer(true)
      path == "/api/v1/session" ->
        Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{"csrf":"tok"}}""")
      path == "/api/v1/supervisor/keys" -> keysAnswer()
      path == "/api/v1/supervisor/force" -> forceAnswer()
      path == "/api/v1/supervisor/start" && rejectAccount && body?.contains("\"account\"") == true ->
        refused(400, "bad_request", "unknown field")
      path.startsWith("/api/v1/supervisor/") -> {
        gate?.let { runBlocking { it.await() } }
        controlAnswer(path.substringAfterLast('/'))
      }
      else -> ackAnswer()
    }
  }
}

private fun ack(report: String = "r1") =
  Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{"report":"$report"}}"""
  )

private fun dataOf(raw: Raw): String = raw.body.substringAfter("\"data\":").removeSuffix("}")

private fun answered(
  data: Raw,
  receipt: String? = null,
  warn: String? = null
): Raw {
  val fields =
    (receipt?.let { """"receipt":"$it",""" } ?: "") +
      (warn?.let { """"warn":"$it",""" } ?: "")
  return Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"w",""" +
      fields +
      """"data":${dataOf(data)}}"""
  )
}

private fun supervisorJson(
  status: String = "running",
  live: Boolean = true,
  resumable: Boolean = false,
  blocked: Boolean = false
) =
  """{"ref":"s1","harness":"claude","model":"sonnet","effort":"low","status":"$status",""" +
    """"live":$live,"pending":0,"resumable":$resumable,"blocked":$blocked}"""

private fun runStatus(
  supervisor: String = supervisorJson(),
  agentState: String = "working"
) = status(emptyList(), "working", agentState, supervisor = supervisor)

private fun stepping(): () -> Long {
  var at = 0L
  return {
    at += 1_000
    at
  }
}

private fun model(board: Board, name: String? = null, elapsed: () -> Long = stepping()) =
  FleetModel(FLEET, name, board, { "4d92…6ed6" }, { "12:41" }, elapsed = elapsed)

private fun FleetModel.takes(): Boolean {
  var ran = false
  act { ran = true }
  return ran
}

private fun FleetModel.now() = state.value

private fun FleetModel.drawn(entry: String): Drawn =
  now().entries.firstOrNull { it.key == entry }?.let { now().drawn(it) } ?: Drawn(entry, null, null)

private suspend fun FleetModel.pressNow(entry: String, keys: List<String>) = pressNow(drawn(entry), keys)

private suspend fun FleetModel.pressAndExpire(entry: String, keys: List<String>) = pressAndExpire(drawn(entry), keys)

private suspend fun FleetModel.forceNow() = forceNow(drawn("blocked:s1"))

private class FakeTray(vararg refs: String) : Tray {
  val posted = refs.associate { "$FLEET/$it" to 1L }.toMutableMap()

  override fun shown() = posted.toMap()

  override fun remove(tag: String) {
    posted.remove(tag)
  }

  fun refs() = posted.keys.map { it.substringAfter('/') }.toSet()
}

private val asked = need("decision", "DECISION", "wait", ""","decision":"d1","title":"Pin it?"""")
private val stuck = workerNeed()
private val written =
  need("report", "REPORT", "neutral", ""","attempt":"a1","report":"r1","title":"Done"""")

private fun tray(board: Board, tray: Tray) =
  FleetModel(FLEET, null, board, { "4d92…6ed6" }, { "12:41" }, tray = tray)

private fun opensOf(json: String) =
  entriesOf(listOf(Json.decodeFromString<Need>(json))).single().opens

class FleetModelTest {
  @Test
  fun theFleetOpensOnTasksWhetherOrNotAnythingWaits() {
    val waiting = model(Board({ status(listOf(report)) }))
    runBlocking { waiting.refresh() }
    assertEquals(Tab.Tasks, waiting.now().tab)
    val quiet = model(Board({ status(emptyList(), "ready", "idle", "2026-11-01T12:41:00Z", "1 running") }))
    runBlocking { quiet.refresh() }
    assertEquals(Tab.Tasks, quiet.now().tab)
  }

  @Test
  fun theDefaultTabReadsTheTasksOnTheFirstPoll() {
    val board = Board({ status(listOf(report)) })
    val model = model(board)
    runBlocking { model.refresh() }
    assertEquals(1, board.calls.count { it.startsWith("GET /api/v1/tasks") })
    assertEquals(Tab.Tasks, model.now().tab)
  }

  @Test
  fun theNeedsCountStaysOnTheNeedsTabWhileTasksShows() {
    val model = model(Board({ status(listOf(report, report)) }))
    runBlocking { model.refresh() }
    assertEquals(2, model.now().waiting)
    assertEquals("Needs, 2 waiting", tabLabel(Tab.Needs, model.now()))
  }

  @Test
  fun aChosenTabSurvivesTheNextPoll() {
    val model = model(Board({ status(listOf(report)) }))
    runBlocking { model.refresh() }
    model.select(Tab.Tasks)
    runBlocking { model.refresh() }
    assertEquals(Tab.Tasks, model.now().tab)
  }

  @Test
  fun aChatChoiceSurvivesANotModified() {
    var calls = 0
    val model = model(Board({ if (calls++ == 0) status(listOf(report)) else Raw(304, "") }))
    runBlocking { model.refresh() }
    model.select(Tab.Chat)
    runBlocking { model.refresh() }
    assertEquals(Tab.Chat, model.now().tab)
  }

  @Test
  fun theBadgesCarryTheCountTheWorstToneAndTheWorkingDot() {
    val model = model(Board({ status(listOf(blocked, decision, report), "failing", "working") }))
    runBlocking { model.refresh() }
    val state = model.now()
    assertEquals(3, state.waiting)
    assertEquals(Tone.Fail, state.tone)
    assertTrue(state.working)
    assertEquals(Badge("failing", Tone.Fail), state.pill)
    assertEquals("atlas", state.name)
    val calm = model(Board({ status(listOf(report), "working", "idle") }))
    runBlocking { calm.refresh() }
    assertFalse(calm.now().working)
    assertEquals(Tone.Neutral, calm.now().tone)
  }

  @Test
  fun theComposerHintIsTheApisWordsInEveryState() {
    val cases =
      listOf(
        Triple("none", "s1 is starting; your message waits.", false),
        Triple("none", "s1 stopped: rate limited; your message waits.", false),
        Triple("none", "No supervisor is running; your message waits.", false),
        Triple("none", "Luvus restarted; your message waits.", false),
        Triple("blocked", "s1 is waiting on a screen in Needs; your message waits too.", true),
        Triple("working", "s1 switches to opus high after this turn; your message waits.", false),
        Triple(
          "blocked",
          "s1 did not answer the resume note; your message waits. Switch to another model from the model menu.",
          true
        ),
        Triple("ready", "", false),
        Triple("working", "", false)
      )
    for ((agent, hint, blocked) in cases) {
      val model = model(Board({ status(emptyList(), agentState = agent, hint = hint) }))
      runBlocking { model.refresh() }
      assertEquals(hint, model.now().hint)
      assertEquals(blocked, model.now().hintBlocked)
    }
  }

  @Test
  fun theTabsSayWhatTheirBadgesShow() {
    val state = FleetState(waiting = 5, working = true)
    assertEquals("Needs, 5 waiting", tabLabel(Tab.Needs, state))
    assertEquals("Tasks", tabLabel(Tab.Tasks, state))
    assertEquals("Chat, supervisor working", tabLabel(Tab.Chat, state))
    assertEquals("Needs", tabLabel(Tab.Needs, FleetState()))
    assertEquals("Chat", tabLabel(Tab.Chat, FleetState()))
  }

  @Test
  fun openingAFleetShowsLoadingBeforeTheFirstAnswer() {
    assertEquals(Body.Loading, body(FleetState(name = "atlas")))
  }

  @Test
  fun aTappedTabBeforeTheFirstAnswerStillShowsLoading() {
    assertEquals(Body.Loading, body(FleetState(name = "atlas", tab = Tab.Tasks)))
    assertEquals(Body.Loading, body(FleetState(name = "atlas", tab = Tab.Needs)))
  }

  @Test
  fun aFailedFirstRequestShowsLoadingUnderTheBand() {
    val band = Band("Can't reach 4d92…6ed6 since 12:41")
    assertEquals(Body.Loading, body(FleetState(name = "atlas", band = band)))
  }

  @Test
  fun theBodyFollowsTheAnswerAndThePairing() {
    assertEquals(Body.Needs, body(FleetState(loaded = true, tab = Tab.Needs)))
    assertEquals(Body.Chat, body(FleetState(loaded = true, tab = Tab.Chat)))
    assertEquals(Body.Unpaired, body(FleetState(unpaired = true)))
  }

  @Test
  fun everyKindHandSendsIsShownInTheBoardsOrder() {
    val kinds =
      listOf(
        "blocked" to "BLOCKED",
        "worker" to "BLOCKED",
        "failure" to "FAILED",
        "limited" to "LIMITED",
        "nosup" to "NO SUPERVISOR",
        "stalled" to "STALLED",
        "resume" to "INTERRUPTED",
        "decision" to "DECISION",
        "report" to "REPORT",
        "quiet" to "QUIET",
        "kept" to "KEPT",
        "artifacts" to "OLD FILES"
      )
    val tones =
      mapOf("blocked" to "fail", "worker" to "fail", "failure" to "fail", "resume" to "fail") +
        listOf("limited", "nosup", "stalled", "decision").associateWith { "wait" }
    val model =
      model(
        Board({ status(kinds.map { (kind, word) -> need(kind, word, tones[kind] ?: "neutral") }) })
      )
    runBlocking { model.refresh() }
    assertEquals(kinds.map { it.first }, model.now().entries.map { it.need.kind })
  }

  @Test
  fun eachKindOpensWhereTheApiCanActOnIt() {
    assertEquals(Opens.Card, opensOf(blocked))
    assertEquals(Opens.Choice, opensOf(decision))
    assertEquals(Opens.Row, opensOf(failure))
    assertEquals(Opens.Report, opensOf(report))
    assertEquals(Opens.Row, opensOf(worker))
    assertEquals(Opens.Card, opensOf(workerNeed()))
    assertEquals(Opens.Card, opensOf(limited))
    assertEquals(Opens.Row, opensOf(need("limited", "LIMITED", "fail", ",\"attempt\":\"a7\"")))
    assertEquals(Opens.Card, opensOf(need("artifacts", "OLD FILES", "neutral")))
  }

  @Test
  fun aWorkerPressSendsOneKeyWithTheItemsOwnGuardToItsAttempt() {
    val board = Board({ status(listOf(workerNeed())) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertEquals("worker:a1", model.now().openKey())
      assertEquals(Notice("a1", "Sent down enter to a1"), model.pressNow("worker:a1", listOf("down", "enter")))
    }
    assertEquals(
      listOf("/api/v1/attempt/a1/keys" to """{"key":"down enter","revision":6,"after":2,"screen":"$DIGEST"}"""),
      board.posts
    )
    assertEquals("Sent down enter · waiting…", model.now().pressed["worker:a1"])
    assertEquals("", model.now().open)
  }

  @Test
  fun aWorkerPressLeavesOutAnEmptyDigest() {
    val board = Board({ status(listOf(workerNeed(digest = ""))) })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
    }
    assertEquals("""{"key":"1","revision":6,"after":2}""", board.posts.single().second)
  }

  @Test
  fun aWorkerConflictKeepsTheCardOpenAndSaysTheScreenMoved() {
    val board = Board({ status(listOf(workerNeed())) }, ackAnswer = { refused(409, "conflict") })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
    }
    assertEquals("worker:a1", model.now().open)
    assertEquals(Notice("a1", "The screen moved; nothing was sent."), model.now().notice)
    assertTrue(model.now().pressed.isEmpty())
  }

  @Test
  fun aPressForACardThatLeftSendsNothingToTheCardOpenNow() {
    var needs = listOf(workerNeed(), workerNeed(ref = "a2"))
    val board = Board({ status(needs) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertEquals("worker:a1", model.now().openKey())
      needs = listOf(workerNeed(ref = "a2"))
      model.refresh()
      assertEquals("worker:a2", model.now().openKey())
      assertNull(model.pressNow("worker:a1", listOf("1")))
      assertNull(model.pressNow("worker:a9", listOf("1")))
    }
    assertTrue(model.now().pressing.isEmpty())
    assertTrue(model.now().pressed.isEmpty())
    assertNull(model.now().notice)
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun aPressForAnotherCardThanTheOpenOneSendsNothing() {
    val board = Board({ status(listOf(workerNeed(), workerNeed(ref = "a2"))) })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.toggle("worker:a2")
      assertEquals("worker:a2", model.now().openKey())
      assertNull(model.pressNow("worker:a1", listOf("1")))
    }
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun aSupervisorPressForAScreenThatLeftSendsNothingToTheWorkerNowOpen() {
    var needs = listOf(blockedNeed(), workerNeed())
    val board = Board({ status(needs, supervisor = supervisor()) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertEquals("blocked:s1", model.now().openKey())
      needs = listOf(workerNeed())
      model.refresh()
      assertEquals("worker:a1", model.now().openKey())
      assertNull(model.pressNow("blocked:s1", listOf("2")))
    }
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun twoQuickPressesOfOneCardSendOnce() {
    val gate = CompletableDeferred<Unit>()
    val board =
      Board({ status(listOf(workerNeed())) }, ackAnswer = {
        runBlocking { gate.await() }
        Raw(200, "{}")
      })
    val model = model(board)
    runBlocking {
      model.refresh()
      launch(Dispatchers.IO) { model.pressNow("worker:a1", listOf("1")) }
      try {
        withTimeout(5_000) { model.state.first { "worker:a1" in it.pressing } }
        val second = async(Dispatchers.IO) { model.pressNow("worker:a1", listOf("2")) }
        assertNull(withTimeout(5_000) { second.await() })
      } finally {
        gate.complete(Unit)
      }
    }
    assertEquals(1, board.posts.size)
    assertEquals("""{"key":"1","revision":6,"after":2,"screen":"$DIGEST"}""", board.posts.single().second)
  }

  @Test
  fun aWorkerWithNoScreenHasNoCardAndNothingToPress() {
    val board = Board({ status(listOf(worker)) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertNull(model.now().openKey())
      assertNull(model.pressNow("worker:a1", listOf("1")))
    }
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun anOpenWorkerCardCountsDownToItsDenyTime() {
    val model = model(Board({ status(listOf(workerNeed(deny = "2026-11-01T12:00:00Z"))) }))
    runBlocking { model.refresh() }
    assertEquals(epoch("2026-11-01T12:00:00Z"), model.now().deadline())
  }

  @Test
  fun theMoreCountComesThrough() {
    val model = model(Board({ status(listOf(report), more = 3) }))
    runBlocking { model.refresh() }
    assertEquals(3, model.now().more)
  }

  @Test
  fun theFirstCardIsOpenAndATapMovesOrClosesIt() {
    val model = model(Board({ status(listOf(blocked, blocked2, report)) }))
    runBlocking { model.refresh() }
    assertEquals("blocked:b1", model.now().openKey())
    model.toggle("blocked:b2")
    assertEquals("blocked:b2", model.now().openKey())
    model.toggle("blocked:b2")
    assertNull(model.now().openKey())
  }

  @Test
  fun aDecisionFirstInTheListOpensByDefaultAndTheCardAfterItIsOneStepOn() {
    val model = model(Board({ status(listOf(decision, blocked)) }))
    runBlocking { model.refresh() }
    assertEquals("decision:d1", model.now().openKey())
    model.step(1)
    assertEquals("blocked:b1", model.now().openKey())
    model.toggle("blocked:b1")
    assertNull(model.now().openKey())
    model.toggle("decision:d1")
    assertEquals("decision:d1", model.now().openKey())
    model.toggle("decision:d1")
    assertNull(model.now().openKey())
  }

  @Test
  fun whenTheOpenCardLeavesTheFirstEntryThatOpensTakesOver() {
    var items = listOf(blocked, blocked2, decision)
    val model = model(Board({ status(items) }))
    runBlocking { model.refresh() }
    model.toggle("blocked:b2")
    items = listOf(decision, blocked)
    runBlocking { model.refresh() }
    assertEquals("decision:d1", model.now().openKey())
  }

  @Test
  fun entriesThatOpenElsewhereAreNeverTheDefaultOpenNorATicket() {
    val model = model(Board({ status(listOf(report, failure, need("kept", "KEPT", "neutral"))) }))
    runBlocking { model.refresh() }
    assertNull(model.now().openKey())
    assertNull(model.now().triage())
    model.step(1)
    assertNull(model.now().openKey())
  }

  @Test
  fun previousAndNextStepTheOpenEntryInListOrderAndStopAtTheEnds() {
    val model = model(Board({ status(listOf(blocked, report, blocked2, decision)) }))
    runBlocking { model.refresh() }
    assertEquals(Triage(1, 3), model.now().triage())
    assertTrue(model.now().triage()!!.first)
    model.step(-1)
    assertEquals("blocked:b1", model.now().openKey())
    model.step(1)
    assertEquals("blocked:b2", model.now().openKey())
    assertEquals(Triage(2, 3), model.now().triage())
    model.step(1)
    assertEquals("decision:d1", model.now().openKey())
    assertEquals(Triage(3, 3), model.now().triage())
    assertTrue(model.now().triage()!!.last)
    model.step(1)
    assertEquals("decision:d1", model.now().openKey())
    model.step(-1)
    model.step(-1)
    assertEquals("blocked:b1", model.now().openKey())
  }

  @Test
  fun theNeedsBarOffersTheNextItemOnlyOnceTheOpenOneIsFinished() {
    var items = listOf(stuck, workerNeed(ref = "a2"), report)
    val model = model(Board({ status(items) }))
    runBlocking {
      model.refresh()
      assertEquals(Offer(null, 2), model.now().needsOffer())

      model.pressNow("worker:a1", listOf("1"))
      assertEquals("worker:a2" to 2, model.now().needsOffer()?.let { it.entry?.key to it.count })

      model.openCard("worker:a2")
      assertEquals("worker:a2", model.now().openKey())
      model.toggle("worker:a2")
      assertNull(model.now().needsOffer())

      model.toggle("worker:a2")
      items = listOf(stuck, report)
      model.refresh()
      assertNull(model.now().openKey())
      assertEquals("report:r1", model.now().needsOffer()?.entry?.key)

      model.showRows()
      assertNull(model.now().openKey())
      assertNull(model.now().needsOffer())
    }
  }

  @Test
  fun leavingNeedsDropsTheOfferOfAFinishedCard() {
    val model = model(Board({ status(listOf(stuck, report)) }))
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
      model.select(Tab.Chat)
      model.select(Tab.Needs)
    }

    assertNull(model.now().needsOffer())
  }

  @Test
  fun theOfferKeepsTheBoardOrderAndPassesWhatHasNoPageToOpen() {
    val attempted = need("failure", "FAILED", "fail", ""","attempt":"a5"""")
    val state = FleetState(waiting = 3, entries = entriesOf(listOf(failure, attempted, report).map(::parsed)))

    assertEquals("failure:f1" to 2, state.offer { it.need.names("r1") }?.let { it.entry?.key to it.count })
    assertEquals("report:r1", state.offer { it.need.kind == "failure" }?.entry?.key)
    assertEquals(
      Offer(null, 1),
      state.copy(waiting = 2, entries = entriesOf(listOf(failure, report).map(::parsed))).offer { it.need.names("r1") }
    )
    assertNull(state.copy(waiting = 1, entries = entriesOf(listOf(parsed(report)))).offer { it.need.names("r1") })
  }

  @Test
  fun theBarOffersNoItemWhoseRefNamesNoPageAndDropsThePageNothing() {
    val model = model(Board({ status(emptyList()) })) { 10_000 }
    val orphans =
      entriesOf(
        listOf(
          Need("report", null, "Done", "REPORT", "neutral"),
          Need("failure", "a1", "Flaky test", "FAILED", "fail")
        )
      )
    assertEquals(Offer(null, 2), FleetState(waiting = 2, entries = orphans).offer { false })
    orphans.forEach { assertEquals("t40\nd9", model.next(it, "t40\nd9")) }
  }

  @Test
  fun aFinishedCardOfferEndsOnceNeedsIsClear() {
    var needs = listOf(stuck, report)
    val model = model(Board({ status(needs) }))
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
      assertEquals("report:r1", model.now().needsOffer()?.entry?.key)
      needs = emptyList()
      model.refresh()
      assertNull(model.now().finished)
      assertNull(model.now().needsOffer())
      needs = listOf(report)
      model.refresh()
      assertNull(model.now().finished)
      assertNull(model.now().needsOffer())
    }
  }

  @Test
  fun showingRowsClearsTheOpenCardsCountdown() {
    val base = 1_700_000_000_000L
    val deny = Instant.ofEpochMilli(base + 61_000).toString()
    val model =
      FleetModel(
        FLEET,
        null,
        Board({ status(listOf(workerNeed(deny = deny), blockedNeed())) }),
        { null },
        { "12:41" },
        4_000,
        { base }
      )
    model.select(Tab.Needs)
    runBlocking { model.refresh() }
    assertEquals("1:01", model.now().left)
    model.showRows()
    assertNull(model.now().left)
    assertNull(model.now().openKey())
  }

  @Test
  fun aCardOrPageThatTheBarOpensTakesNothingForHalfASecond() {
    var clock = 0L
    val model = model(Board({ status(listOf(stuck, workerNeed(ref = "a2"))) })) { clock }
    var ran = 0
    model.landed { ran++ }
    assertEquals(1, ran)
    runBlocking { model.refresh() }
    clock = 10_000
    model.openCard("worker:a2")
    model.land()

    clock += 499
    assertFalse(model.takes())
    model.landed { ran++ }
    assertEquals(1, ran)

    clock += 1
    assertTrue(model.takes())
    model.landed { ran++ }
    assertEquals(2, ran)
    clock += 500
    model.openCard("worker:a2")
    assertFalse(model.takes())
    clock += 500
    assertTrue(model.takes())
  }

  @Test
  fun aTapOnTheBarOpensACardOnNeedsAndPutsAPageInThePlaceOfTheOneShown() {
    val model = model(Board({ status(listOf(asked, report)) })) { 10_000 }
    runBlocking { model.refresh() }
    val (card, page) = model.now().entries
    model.select(Tab.Chat)

    assertEquals("t40\nr1", model.next(page, "t40\nd9"))
    var ran = false
    model.landed { ran = true }
    assertFalse(ran)

    assertEquals("", model.next(card, "t40\nd9"))
    assertEquals(Tab.Needs, model.now().tab)
    assertEquals(card.key, model.now().openKey())
    assertFalse(model.takes())
  }

  @Test
  fun steppingWithNothingOpenOpensNothing() {
    val model = model(Board({ status(listOf(blocked, blocked2)) }))
    runBlocking { model.refresh() }
    model.toggle("blocked:b1")
    assertNull(model.now().triage())
    model.step(1)
    assertNull(model.now().openKey())
  }

  @Test
  fun aClosedFirstEntryStaysClosedUntilTheFirstEntryChanges() {
    var items = listOf(blocked, blocked2)
    val model = model(Board({ status(items) }))
    runBlocking { model.refresh() }
    model.toggle("blocked:b1")
    items = listOf(blocked, blocked2, decision)
    runBlocking { model.refresh() }
    assertNull(model.now().openKey())
    items = listOf(blocked2, decision)
    runBlocking { model.refresh() }
    assertEquals("blocked:b2", model.now().openKey())
  }

  @Test
  fun anEntryOpenedByHandStaysOpenWhileTheListChangesAroundIt() {
    var items = listOf(blocked, blocked2)
    val model = model(Board({ status(items) }))
    runBlocking { model.refresh() }
    model.step(1)
    items = listOf(decision, blocked, blocked2)
    runBlocking { model.refresh() }
    assertEquals("blocked:b2", model.now().openKey())
    assertEquals(Triage(3, 3), model.now().triage())
  }

  @Test
  fun onNeedsNoOtherCardEverTakesTheShownOnesPlace() {
    var needs = listOf(workerNeed())
    val board = Board({ status(needs, supervisor = supervisor()) })
    val model = model(board)
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      needs = listOf(blockedNeed(), workerNeed())
      model.refresh()
      assertEquals("worker:a1", model.now().openKey())
      assertNull(model.pressNow("blocked:s1", listOf("1")))
      needs = listOf(blockedNeed(), workerNeed(ref = "a2"))
      model.refresh()
      assertNull(model.now().openKey())
      assertNull(model.pressNow("blocked:s1", listOf("1")))
      assertNull(model.pressNow("worker:a2", listOf("1")))
      needs = listOf(workerNeed())
      model.refresh()
      assertNull(model.now().openKey())
    }
    assertTrue(board.posts.isEmpty())
    model.select(Tab.Tasks)
    model.select(Tab.Needs)
    assertEquals("worker:a1", model.now().openKey())
  }

  @Test
  fun onNeedsNoCardAppearsByItselfAmongRowsButOneAfterAllClearDoes() {
    var needs = listOf(report)
    val model = model(Board({ status(needs) }))
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      needs = listOf(blocked, report)
      model.refresh()
      assertNull(model.now().openKey())
      needs = emptyList()
      model.refresh()
      needs = listOf(blocked)
      model.refresh()
    }
    assertEquals("blocked:b1", model.now().openKey())
  }

  @Test
  fun onNeedsAPressLeavesTheNextItemClosed() {
    var needs = listOf(workerNeed(), workerNeed(ref = "a2"))
    val model = model(Board({ status(needs) }))
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
      needs = listOf(workerNeed(ref = "a2"))
      model.refresh()
    }
    assertNull(model.now().openKey())
  }

  @Test
  fun aPressAnotherDeviceBeatOpensNoOtherCard() {
    var needs = listOf(workerNeed(), workerNeed(ref = "a2"))
    val board =
      Board({ status(needs) }, ackAnswer = {
        needs = listOf(workerNeed(ref = "a2"))
        refused(409, "conflict")
      })
    val model = model(board)
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
      assertNull(model.pressNow("worker:a2", listOf("1")))
    }
    assertNull(model.now().openKey())
    assertEquals(Notice("a1", "The screen moved; nothing was sent."), model.now().notice)
    assertEquals(1, board.posts.size)
  }

  @Test
  fun aRefusedPressDoesNotPullTheOperatorBackFromAnotherCard() {
    val gate = CompletableDeferred<Unit>()
    val board =
      Board({ status(listOf(workerNeed(), workerNeed(ref = "a2"))) }, ackAnswer = {
        runBlocking { gate.await() }
        refused(409, "conflict")
      })
    val model = model(board)
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      val press = async(Dispatchers.IO) { model.pressNow("worker:a1", listOf("1")) }
      try {
        withTimeout(5_000) { model.state.first { "worker:a1" in it.pressing } }
        model.toggle("worker:a2")
      } finally {
        gate.complete(Unit)
      }
      withTimeout(5_000) { press.await() }
    }
    assertEquals("worker:a2", model.now().openKey())
  }

  @Test
  fun anAlertTapShowsTheWorstItemEvenWithAnotherCardShown() {
    var needs = listOf(workerNeed())
    val model = model(Board({ status(needs, supervisor = supervisor()) }))
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      needs = listOf(blockedNeed(), workerNeed())
      model.openWorst()
    }
    assertEquals("blocked:s1", model.now().openKey())
  }

  @Test
  fun aCardTakesNoPressUntilItHasBeenOpenHalfASecond() {
    var ms = 0L
    val board = Board({ status(listOf(workerNeed()), supervisor = supervisor()) })
    val model = model(board) { ms }
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      assertNull(model.pressNow("worker:a1", listOf("1")))
      assertFalse(model.takes())
      ms = 499
      model.refresh()
      assertNull(model.pressNow("worker:a1", listOf("1")))
      assertFalse(model.takes())
      assertTrue(board.posts.isEmpty())
      ms = 500
      assertTrue(model.takes())
      model.pressNow("worker:a1", listOf("2"))
    }
    assertEquals(1, board.posts.size)
    assertTrue(board.posts.single().second.orEmpty().contains(""""key":"2""""))
  }

  @Test
  fun everyWayOfOpeningACardStartsThePauseAgain() {
    var ms = 0L
    var needs = listOf(blockedNeed(), workerNeed())
    val model = model(Board({ status(needs, supervisor = supervisor()) })) { ms }
    fun waits(way: String) {
      assertFalse(way, model.takes())
      ms += 500
      assertTrue(way, model.takes())
    }
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      waits("the first load")
      model.toggle("blocked:s1")
      assertFalse("no card", model.takes())
      model.toggle("worker:a1")
      waits("a tapped row")
      model.toggle("worker:a1")
      model.toggle("worker:a1")
      waits("the same row again")
      model.pressNow("worker:a1", listOf("1"))
      assertNull("a pressed card closes", model.now().openKey())
      model.toggle("worker:a1")
      waits("a pressed card opened again")
      model.step(-1)
      waits("an arrow")
      model.select(Tab.Tasks)
      model.select(Tab.Needs)
      waits("the Needs tab")
      model.openWorst()
      waits("an alert")
      model.appear()
      waits("the fleet shown again")
      needs = emptyList()
      model.refresh()
      assertFalse("all clear", model.takes())
      needs = listOf(workerNeed())
      model.refresh()
      waits("a card after all clear")
    }
  }

  @Test
  fun anAlertOpensNothingOnceTheOperatorHasOpenedACard() {
    var needs = listOf(blockedNeed(), workerNeed())
    var during: () -> Unit = {}
    val model =
      model(
        Board({
          during()
          status(needs, supervisor = supervisor())
        })
      )
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      during = { model.toggle("worker:a1") }
      model.openWorst()
      assertEquals("worker:a1", model.now().openKey())
      during = {
        model.toggle("blocked:s1")
        needs = listOf(workerNeed())
        during = {}
      }
      model.openWorst()
    }
    assertNull(model.now().openKey())
  }

  @Test
  fun anAlertThatCannotReadLeavesOnlyTheRows() {
    var down = false
    val model =
      model(
        Board({
          if (down) refused(502, "unreachable")
          else status(listOf(blockedNeed()), supervisor = supervisor())
        })
      )
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      down = true
      model.openWorst()
    }
    assertNull(model.now().openKey())
  }

  @Test
  fun anAlertForNeedsStartsTheOpening() = onMain {
    var needs = listOf(workerNeed())
    val model = model(Board({ status(needs, supervisor = supervisor()) }))
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      needs = listOf(blockedNeed(), workerNeed())
      model.arrive(Tab.Needs)
      withTimeout(10_000) { model.state.first { it.openKey() == "blocked:s1" } }
    }
  }

  @Test
  fun theCountdownFollowsTheCardThatIsOpened() {
    val base = 1_700_000_000_000L
    val deny = Instant.ofEpochMilli(base + 61_000).toString()
    var needs = listOf(blockedNeed(), workerNeed(deny = deny))
    val board = Board({ status(needs, supervisor = supervisor()) })
    val model = FleetModel(FLEET, null, board, { null }, { "12:41" }, 4_000, { base })
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      assertNull(model.now().left)
      model.toggle("worker:a1")
      assertEquals("1:01", model.now().left)
      model.step(-1)
      assertNull(model.now().left)
      model.step(1)
      assertEquals("1:01", model.now().left)
      model.toggle("worker:a1")
      assertNull(model.now().left)
      needs = listOf(workerNeed(deny = deny, ref = "a2"), workerNeed(deny = deny))
      model.refresh()
      assertNull(model.now().left)
      model.openWorst()
    }
    assertEquals("worker:a2", model.now().openKey())
    assertEquals("1:01", model.now().left)
  }

  @Test
  fun aPressThatAnswersLateLeavesTheCardOpenedSince() {
    lateinit var model: FleetModel
    val board =
      Board(
        { status(listOf(workerNeed(), workerNeed(ref = "a2")), supervisor = supervisor()) },
        ackAnswer = {
          model.toggle("worker:a2")
          Raw(200, "{}")
        }
      )
    model = model(board)
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      model.pressNow("worker:a1", listOf("1"))
    }
    assertEquals("worker:a2", model.now().openKey())
    assertEquals("Sent 1 · waiting…", model.now().pressed["worker:a1"])
  }

  @Test
  fun markReadPostsTheAckAndTheNextPollDropsTheItem() {
    var read = false
    val board =
      Board({ status(if (read) listOf(decision) else listOf(report, decision)) }, { read = true; ack() })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
    }
    assertTrue("POST /api/v1/report/r1/ack" in board.calls)
    assertEquals(listOf("decision"), model.now().entries.map { it.need.kind })
    assertNull(model.now().notice)
    assertTrue(model.now().marking.isEmpty())
  }

  @Test
  fun theButtonStaysOffUntilTheItemLeavesAndASecondTapSendsNothing() {
    val board = Board({ status(listOf(report)) }, { ack() })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
      model.acknowledge("r1")
    }
    assertEquals(setOf("r1"), model.now().marking)
    assertEquals(1, board.calls.count { it == "POST /api/v1/report/r1/ack" })
  }

  @Test
  fun aRefusedMarkReadSaysSoKeepsTheItemAndTurnsTheButtonBackOn() {
    val board = Board({ status(listOf(report)) }, { refused(409, "conflict") })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
    }
    assertEquals(Notice("r1", "r1 is already read."), model.now().notice)
    assertEquals(listOf("report"), model.now().entries.map { it.need.kind })
    assertTrue(model.now().marking.isEmpty())
  }

  @Test
  fun aLostAckIsNotClaimedAsDoneNorAsFailed() {
    val board = Board({ status(listOf(report)) }, { throw BoardError.Lost })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
    }
    assertEquals(Notice("r1", "Not sure r1 was marked read."), model.now().notice)
  }

  @Test
  fun aNoticeGoesWhenDismissedButNotAnIdenticalLaterOne() {
    val board = Board({ status(listOf(report)) }, { refused(404, "not_found") })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
    }
    val first = checkNotNull(model.now().notice)
    runBlocking { model.acknowledge("r1") }
    val second = checkNotNull(model.now().notice)
    assertEquals(first, second)
    model.dismiss(first)
    assertEquals(second, model.now().notice)
    model.dismiss(second)
    assertNull(model.now().notice)
  }

  @Test
  fun aRefusalNoticeExpiresOnItsOwn() {
    val board = Board({ status(listOf(report)) }, { refused(409, "conflict") })
    val model = FleetModel(FLEET, null, board, { null }, { "12:41" }, 50)
    runBlocking {
      model.refresh()
      withTimeout(5_000) {
        val expiry = launch(Dispatchers.IO) { model.acknowledgeAndExpire("r1") }
        model.state.first { it.notice != null }
        model.state.first { it.notice == null }
        expiry.join()
      }
    }
    assertNull(model.now().notice)
  }

  @Test
  fun anAckTheBoardTookButAnswersUnreadableIsNotAFailure() {
    val board = Board({ status(listOf(report)) }, { Raw(200, "not json") })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.acknowledge("r1")
    }
    assertNull(model.now().notice)
  }

  @Test
  fun allClearKeepsTheTimeItClearedAndTheSummary() {
    val model =
      model(Board({ status(emptyList(), "ready", "idle", "2026-11-01T12:41:00Z", "1 running · 6 inbox") }))
    runBlocking { model.refresh() }
    val state = model.now()
    assertTrue(state.entries.isEmpty())
    assertEquals("12:41", state.cleared)
    assertEquals("1 running · 6 inbox", state.summary)
    assertTrue(state.loaded)
  }

  @Test
  fun anUnreachableHostShowsTheBandAndKeepsTheLastItems() {
    var down = false
    val board = Board({ if (down) throw BoardError.Unreachable else status(listOf(report)) })
    val model = model(board)
    runBlocking { model.refresh() }
    down = true
    runBlocking { model.refresh() }
    assertEquals("Can't reach 4d92…6ed6 since 12:41", model.now().band?.title)
    assertEquals(listOf("report"), model.now().entries.map { it.need.kind })
    down = false
    runBlocking { model.refresh() }
    assertNull(model.now().band)
  }

  @Test
  fun aFirstOpenWithTheHostDownKeepsTheNameShowsTheBandAndPicksNoTabYet() {
    val model = model(Board({ throw BoardError.Unreachable }), "atlas")
    runBlocking { model.refresh() }
    val state = model.now()
    assertEquals("atlas", state.name)
    assertEquals("Can't reach 4d92…6ed6 since 12:41", state.band?.title)
    assertFalse(state.loaded)
    assertNull(state.tab)
  }

  @Test
  fun aPairingTheBoardDroppedMarksTheFleetUnpaired() {
    val model = model(Board({ throw BoardError.Unpaired }))
    runBlocking { model.refresh() }
    assertTrue(model.now().unpaired)
  }

  @Test
  fun aPressSendsTheGuardAndTheSupervisorRef() {
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor()) },
        keysAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 8, pressed = 1)) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      assertEquals(Notice("s1", "Sent 2 to s1"), model.pressNow("blocked:s1", listOf("2")))
    }
    assertEquals(listOf("POST /api/v1/supervisor/keys"), board.calls.filter { it.startsWith("POST") })
    assertEquals(
      """{"keys":["2"],"revision":7,"digest":"$DIGEST","after":0,"ref":"s1"}""",
      board.posts.single().second
    )
    assertEquals(8L, model.now().supervisor?.keys?.revision)
    assertEquals(1L, model.now().supervisor?.keys?.pressed)
    assertEquals("Sent 2 · waiting…", model.now().pressed["blocked:s1"])
    assertEquals("", model.now().open)
  }

  @Test
  fun anOptionWithSeveralKeysSendsThemInOneBody() {
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor()) },
        keysAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 8, pressed = 1)) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.pressNow("blocked:s1", listOf("down", "enter"))
    }
    assertEquals(
      """{"keys":["down","enter"],"revision":7,"digest":"$DIGEST","after":0,"ref":"s1"}""",
      board.posts.single().second
    )
  }

  @Test
  fun aConflictReopensTheFreshScreenAndSendsNothingElse() {
    var fresh = false
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor(revision = if (fresh) 8 else 7)) },
        keysAnswer = {
          fresh = true
          refused(409, "conflict")
        }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.pressNow("blocked:s1", listOf("2"))
    }
    assertEquals("blocked:s1", model.now().open)
    assertEquals(Notice("s1", "The screen moved; nothing was sent."), model.now().notice)
    assertEquals(8L, model.now().supervisor?.keys?.revision)
    assertEquals(1, board.calls.count { it == "POST /api/v1/supervisor/keys" })
    assertTrue(model.now().pressed.isEmpty())
  }

  @Test
  fun aPressWithNoSupervisorSendsNothing() {
    val board = Board({ status(listOf(blockedNeed())) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertNull(model.pressNow("blocked:s1", listOf("2")))
    }
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun aPressForAChangedQuestionCarriesTheDrawnGuardOnce() {
    var needs = listOf(blockedNeed())
    var held = supervisor()
    val board =
      Board(
        { status(needs, supervisor = held) },
        keysAnswer = { refused(409, "conflict") },
        ackAnswer = { refused(409, "conflict") }
      )
    val model = model(board)
    model.select(Tab.Needs)
    runBlocking {
      model.refresh()
      val blocked = model.drawn("blocked:s1")
      held = supervisor(revision = 8)
      model.refresh()
      assertEquals("The screen moved; nothing was sent.", model.pressNow(blocked, listOf("2"))?.text)
      needs = listOf(workerNeed())
      model.refresh()
      model.toggle("worker:a1")
      val worker = model.drawn("worker:a1")
      needs = listOf(workerNeed(digest = "moved"))
      model.refresh()
      assertEquals("The screen moved; nothing was sent.", model.pressNow(worker, listOf("1"))?.text)
    }
    assertEquals(
      listOf(
        "/api/v1/supervisor/keys" to """{"keys":["2"],"revision":7,"digest":"$DIGEST","after":0,"ref":"s1"}""",
        "/api/v1/attempt/a1/keys" to """{"key":"1","revision":6,"after":2,"screen":"$DIGEST"}"""
      ),
      board.posts
    )
  }

  @Test
  fun aForcedTypeForAScreenThatMovedSendsNothingAndReadsAgain() {
    val next = supervisor().replace(""""ref":"s1"""", """"ref":"s2"""")
    listOf("another question" to supervisor(revision = 8), "another supervisor" to next, "no supervisor" to null)
      .forEach { (way, after) ->
        var held: String? = supervisor()
        val board = Board({ status(listOf(blockedNeed()), supervisor = held) })
        val model = model(board)
        runBlocking {
          model.refresh()
          val drawn = model.drawn("blocked:s1")
          held = after
          model.refresh()
          val reads = board.calls.size
          assertEquals(way, "s1 moved; nothing was typed.", model.forceNow(drawn)?.text)
          assertTrue(way, board.calls.size > reads)
        }
        assertTrue(way, board.posts.isEmpty())
      }
  }

  @Test
  fun aSupervisorControlActsOnlyOnTheSupervisorThatWasDrawn() {
    var held = supervisor()
    val model = model(Board({ status(listOf(blockedNeed()), supervisor = held) }))
    var ran = 0
    runBlocking {
      model.refresh()
      val drawn = model.drawn("blocked:s1")
      model.onSupervisor(drawn) { ran++ }
      held = supervisor().replace(""""ref":"s1"""", """"ref":"s2"""")
      model.refresh()
      model.onSupervisor(drawn) { ran++ }
    }
    assertEquals(1, ran)
    assertEquals(Notice("s1", "The supervisor changed; nothing was done."), model.now().notice)
  }

  @Test
  fun theForceBodyNamesTheSupervisorOnScreen() {
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor()) },
        forceAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 9)) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.forceNow()
    }
    assertEquals(listOf("POST /api/v1/supervisor/force"), board.calls.filter { it.startsWith("POST") })
    assertEquals("""{"ref":"s1"}""", board.posts.single().second)
    assertEquals(9L, model.now().supervisor?.keys?.revision)
    assertEquals(Notice("s1", "Typed the queued messages to s1."), model.now().notice)
  }

  @Test
  fun eachControlPostsItsPathAndTheBodyTheBoardExpects() {
    val board = Board({ runStatus() }, controlAnswer = { answered(runStatus()) })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.controlNow(HeadControl.Start)
      model.controlNow(HeadControl.Resume)
      model.controlNow(HeadControl.Interrupt)
      assertNull(model.controlNow(HeadControl.Stop, now = 1_000))
      assertEquals(5_000L, model.now().stopArmedUntil)
      model.controlNow(HeadControl.Stop, now = 2_000)
    }
    assertEquals(
      listOf(
        "/api/v1/supervisor/start" to "",
        "/api/v1/supervisor/resume" to "",
        "/api/v1/supervisor/interrupt" to """{"ref":"s1"}""",
        "/api/v1/supervisor/stop" to """{"ref":"s1"}"""
      ),
      board.posts
    )
  }

  @Test
  fun needsNameTheAccountOfTheirSupervisorOrWorker() {
    val sup = supervisor().replace(""""harness":"claude"""", """"harness":"claude","account":"work"""")
    val parsed = boardJson.decodeFromString(Supervisor.serializer(), sup)
    assertEquals("claude (work) sonnet low", supervisorLabel(parsed))
    val entry = Entry(parsed(workerNeed().replace(""""attempt_meta":{"harness":"codex"}""", """"attempt_meta":{"harness":"codex","account":"personal"}""")), Opens.Row)
    assertEquals("a1 · t9 · codex (personal)", meta(entry, parsed, null))
  }

  @Test
  fun aStartSendsTheChosenAccountOnlyWhenTheBoardOffersOne() = runBlocking {
    val old = Board({ runStatus() }, controlAnswer = { answered(runStatus()) }, rejectAccount = true)
    val model = model(old)
    model.refresh()
    model.controlNow(HeadControl.Start)
    assertEquals(listOf("/api/v1/supervisor/start" to ""), old.posts)
    assertNull(model.now().headNote)
    model.controlNow(HeadControl.Start, account = offeredStartAccount(ModelsState(accounts = emptyList()), "work"))
    assertEquals("", old.posts.last().second)
    assertNull(model.now().headNote)
    model.controlNow(HeadControl.Start, account = "work")
    assertEquals("unknown field", model.now().headNote?.text)
    val current = Board({ runStatus() }, controlAnswer = { answered(runStatus()) })
    val fresh = model(current)
    fresh.refresh()
    fresh.controlNow(HeadControl.Start, account = "work")
    assertEquals("""{"account":"work"}""", current.posts.last().second)
    assertNull(fresh.now().headNote)
  }

  @Test
  fun theFirstStopPressOnlyArmsAndTheSecondSendsOnce() {
    val board = Board({ runStatus() }, controlAnswer = { answered(runStatus()) })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertNull(model.controlNow(HeadControl.Stop, now = 1_000))
      assertTrue(board.posts.isEmpty())
      model.controlNow(HeadControl.Stop, now = 2_000)
      assertNull(model.controlNow(HeadControl.Stop, now = 3_000))
    }
    assertEquals(listOf("/api/v1/supervisor/stop" to """{"ref":"s1"}"""), board.posts)
  }

  @Test
  fun anotherControlDisarmsStop() {
    val board = Board({ runStatus() }, controlAnswer = { answered(runStatus()) })
    val model = model(board)
    runBlocking {
      model.refresh()
      model.controlNow(HeadControl.Stop, now = 1_000)
      model.controlNow(HeadControl.Interrupt)
    }
    assertNull(model.now().stopArmedUntil)
    assertEquals(listOf("/api/v1/supervisor/interrupt" to """{"ref":"s1"}"""), board.posts)
  }

  @Test
  fun aRefreshThatMovesTheSupervisorDisarmsStop() {
    var running = true
    val board =
      Board(
        {
          if (running) runStatus()
          else runStatus(supervisorJson(status = "stopped", live = false, resumable = true))
        },
        controlAnswer = { answered(runStatus()) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.controlNow(HeadControl.Stop, now = 1_000)
      assertEquals(5_000L, model.now().stopArmedUntil)
      running = false
      model.refresh()
    }
    assertNull(model.now().stopArmedUntil)
  }

  @Test
  fun theReceiptAndWarnLandInTheHead() {
    val warn = "claude model acme-opus is not an alias; starting anyway"
    val board =
      Board(
        { runStatus() },
        controlAnswer = { answered(runStatus(), "Interrupt sent to s1", warn) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      val note = model.controlNow(HeadControl.Interrupt)
      assertEquals("Interrupt sent to s1", note?.text)
      assertEquals(Tone.Neutral, note?.tone)
      assertEquals(warn, note?.warn)
      assertEquals(note, model.now().headNote)
    }
  }

  @Test
  fun anAcceptedControlKeepsItsWarnAndAsksForAFreshStatus() {
    val warn = "the action went through, but the status could not be read: lost; refresh to see it"
    val board =
      Board(
        { runStatus() },
        controlAnswer = {
          Raw(
            200,
            """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"w",""" +
              """"receipt":"Starting the supervisor…","warn":"$warn","data":{"accepted":true}}"""
          )
        }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      val before = board.calls.count { it.startsWith("GET /api/v1/status") }
      model.controlNow(HeadControl.Resume)
      assertEquals(before + 1, board.calls.count { it.startsWith("GET /api/v1/status") })
    }
    assertEquals(warn, model.now().headNote?.warn)
  }

  @Test
  fun aConflictKeepsTheBoardsOwnSentence() {
    val stopped = "conflict: no supervisor is running; start one"
    val running = "conflict: supervisor s1 is running"
    runBlocking {
      val stopBoard =
        Board({ runStatus() }, controlAnswer = { refused(409, "conflict", stopped) })
      val stopModel = model(stopBoard)
      stopModel.refresh()
      stopModel.controlNow(HeadControl.Stop, now = 1_000)
      stopModel.controlNow(HeadControl.Stop, now = 2_000)
      assertEquals(stopped, stopModel.now().headNote?.text)

      val startBoard =
        Board(
          { status(emptyList(), "ready", "idle") },
          controlAnswer = { refused(409, "conflict", running) }
        )
      val startModel = model(startBoard)
      startModel.refresh()
      startModel.controlNow(HeadControl.Start, now = 1_000)
      assertEquals(running, startModel.now().headNote?.text)
      assertEquals(Tone.Fail, startModel.now().headNote?.tone)
    }
  }

  @Test
  fun aConflictWithNoSentenceStaysNeutral() {
    val board =
      Board(
        { runStatus() },
        controlAnswer = { Raw(409, """{"error":{"code":"conflict"}}""") }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.controlNow(HeadControl.Stop, now = 1_000)
      model.controlNow(HeadControl.Stop, now = 2_000)
    }
    assertEquals("The Board refused it; nothing was sent.", model.now().headNote?.text)
  }

  @Test
  fun noControlRunsWhileAnotherIsInFlight() {
    val gate = CompletableDeferred<Unit>()
    val board =
      Board(
        { runStatus() },
        controlAnswer = { answered(runStatus(), "Interrupt sent to s1") },
        gate = gate
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      withTimeout(5_000) {
        val first = launch(Dispatchers.IO) { model.controlNow(HeadControl.Interrupt) }
        try {
          model.state.first { it.controlBusy != null }
          val second = async(Dispatchers.IO) { model.controlNow(HeadControl.Interrupt) }
          assertNull(second.await())
        } finally {
          gate.complete(Unit)
        }
        first.join()
      }
    }
    assertEquals(listOf("/api/v1/supervisor/interrupt"), board.posts.map { it.first })
  }

  @Test
  fun theStopArmExpiresAndTheNextPressOnlyArmsAgain() {
    val board =
      Board({ runStatus() }, controlAnswer = { answered(runStatus(), "s1 stopping") })
    val model =
      FleetModel(
        FLEET,
        null,
        board,
        { null },
        { "12:41" },
        nowMillis = { 0L },
        stopArmMillis = 50
      )
    runBlocking {
      model.refresh()
      val press = launch(Dispatchers.IO) { model.stopNow() }
      withTimeout(5_000) { model.state.first { it.stopArmedUntil != null } }
      withTimeout(5_000) { press.join() }
      assertNull(model.now().stopArmedUntil)
      assertNull(model.controlNow(HeadControl.Stop, now = 50))
      assertTrue(board.posts.isEmpty())
    }
  }

  @Test
  fun aControlWithNoSupervisorSendsNothing() {
    val board = Board({ status(emptyList(), "ready", "idle") })
    val model = model(board)
    runBlocking {
      model.refresh()
      assertNull(model.controlNow(HeadControl.Interrupt))
      assertNull(model.controlNow(HeadControl.Resume))
    }
    assertTrue(board.posts.isEmpty())
  }

  @Test
  fun aReceiptAndItsWarnGoAwayOnTheirOwn() {
    val warn = "starting anyway"
    val board =
      Board(
        { runStatus() },
        controlAnswer = { answered(runStatus(), "Interrupt sent to s1", warn) }
      )
    val model =
      FleetModel(
        FLEET,
        null,
        board,
        { null },
        { "12:41" },
        4_000,
        { 0L },
        receiptMillis = 50,
        errorMillis = 75,
        warnMillis = 100
      )
    runBlocking {
      model.refresh()
      withTimeout(5_000) {
        val expiry = launch(Dispatchers.IO) { model.controlAndExpire(HeadControl.Interrupt) }
        assertEquals(
          "Interrupt sent to s1",
          model.state.first { it.headNote != null }.headNote?.text
        )
        assertEquals(warn, model.now().headNote?.warn)
        model.state.first { it.headNote == null }
        expiry.join()
      }
    }
    assertNull(model.now().headNote)
  }

  @Test
  fun anOlderReceiptTimerLeavesANewerIdenticalReceiptAlone() {
    val board =
      Board(
        { runStatus() },
        controlAnswer = { answered(runStatus(), "Interrupt sent to s1") }
      )
    val model =
      FleetModel(
        FLEET,
        null,
        board,
        { null },
        { "12:41" },
        receiptMillis = 1_000
      )
    runBlocking {
      model.refresh()
      val earlier = launch(Dispatchers.IO) { model.controlAndExpire(HeadControl.Interrupt) }
      withTimeout(5_000) { model.state.first { it.headNote != null } }
      val newer = model.controlNow(HeadControl.Interrupt)
      assertNotNull(newer)
      withTimeout(5_000) { earlier.join() }
      assertEquals(newer, model.now().headNote)
    }
  }

  @Test
  fun aPressReceiptAndItsWaitingLineGoAwayOnTheirOwn() {
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor()) },
        keysAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 8, pressed = 1)) }
      )
    val model = FleetModel(FLEET, null, board, { null }, { "12:41" }, 50, elapsed = stepping())
    runBlocking {
      model.refresh()
      withTimeout(5_000) {
        val expiry = launch(Dispatchers.IO) { model.pressAndExpire("blocked:s1", listOf("2")) }
        assertEquals("Sent 2 · waiting…", model.state.first { it.notice != null }.pressed["blocked:s1"])
        model.state.first { it.notice == null }
        expiry.join()
      }
    }
    assertNull(model.now().notice)
    assertTrue(model.now().pressed.isEmpty())
  }

  @Test
  fun aReplacedReceiptClearsTheWaitingLine() {
    val board =
      Board(
        { status(listOf(blockedNeed()), supervisor = supervisor()) },
        keysAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 8, pressed = 1)) },
        forceAnswer = { status(listOf(blockedNeed()), supervisor = supervisor(revision = 9)) }
      )
    val model = model(board)
    runBlocking {
      model.refresh()
      model.pressNow("blocked:s1", listOf("2"))
      assertEquals("Sent 2 · waiting…", model.now().pressed["blocked:s1"])
      model.toggle("blocked:s1")
      model.forceNow()
    }
    assertEquals(Notice("s1", "Typed the queued messages to s1."), model.now().notice)
    assertTrue(model.now().pressed.isEmpty())
  }

  @Test
  fun theCountdownTicksLocallyAndSaysWhenTheScreenWasDenied() {
    val base = 1_700_000_000_000L
    var clock = base
    val board = Board({ status(listOf(blockedNeed(deny = Instant.ofEpochMilli(base + 61_000).toString())), supervisor = supervisor()) })
    val model = FleetModel(FLEET, null, board, { null }, { "12:41" }, 4_000, { clock })
    runBlocking {
      model.refresh()
      assertEquals("1:01", model.now().left)
      val polls = board.calls.count { it.startsWith("GET /api/v1/status") }
      clock += 60_000
      assertNull(model.tickOnce())
      assertEquals("0:01", model.now().left)
      assertEquals(polls, board.calls.count { it.startsWith("GET /api/v1/status") })
      clock += 1_000
      assertEquals("The screen was denied.", model.tickOnce()?.text)
      assertNull(model.now().left)
      assertEquals(polls + 1, board.calls.count { it.startsWith("GET /api/v1/status") })
    }
  }

  @Test
  fun theTasksRequestNamesAllOnlyWhenTheFinishedGroupIsExpanded() {
    val board = Board({ status(listOf(report)) })
    val model = model(board)
    model.select(Tab.Tasks)
    runBlocking {
      model.loadTasks()
      model.loadTasks(all = true)
    }
    assertEquals(
      listOf("GET /api/v1/tasks", "GET /api/v1/tasks?all=1"),
      board.calls.filter { it.startsWith("GET /api/v1/tasks") }
    )
  }

  @Test
  fun theGroupsKeepTheBoardsOrderAndTheFinishedCountSurvivesTheFiveShown() {
    val model = model(Board({ status(listOf(report)) }))
    model.select(Tab.Tasks)
    runBlocking { model.loadTasks() }
    var tasks = model.now().tasks
    assertEquals(listOf("Active", "Inbox", "Finished"), tasks.groups.map { it.name })
    assertEquals(5, tasks.groups.last().tasks.size)
    assertEquals(7, tasks.finished)
    assertEquals(0, tasks.hidden)
    runBlocking { model.loadTasks(all = true) }
    tasks = model.now().tasks
    assertEquals(listOf("Active", "Inbox", "Done", "Abandoned"), tasks.groups.map { it.name })
    assertEquals(listOf(5, 2), tasks.groups.drop(2).map { it.tasks.size })
    assertEquals(7, tasks.groups.drop(2).sumOf { it.tasks.size })
    assertEquals(0, tasks.hidden)
  }

  @Test
  fun aSubTaskTakesOneIndentAndSaysUnderOnlyWhenItsParentIsElsewhere() {
    val group =
      TaskGroup(
        "Inbox",
        4,
        listOf(
          TaskRow("t1", "Parent", "running"),
          TaskRow("t2", "Child", "idle", parent = "t1"),
          TaskRow("t3", "Grandchild", "idle", parent = "t2"),
          TaskRow("t4", "Elsewhere", "idle", parent = "t9")
        )
      )
    assertEquals(listOf(0, 1, 1, 0), lines(group).map { it.depth })
    assertEquals(listOf(null, null, null, "t9"), lines(group).map { it.under })
    assertEquals("idle · under t9", taskMeta(lines(group).last()))
  }

  @Test
  fun waitsReadAsTheBoardWritesThem() {
    assertEquals(
      "Waits until Nov 14: the laptop is away",
      waitsLine(TaskWaits("2026-11-14T09:00:00Z", "the laptop is away"))
    )
    assertEquals("Waits until Nov 14", waitsLine(TaskWaits("2026-11-14T09:00:00Z")))
  }

  @Test
  fun theTaskBodyNamesLoadingFailedEmptyAndRows() {
    assertEquals(TasksBody.Loading, tasksBody(TasksState()))
    assertEquals(TasksBody.Failed, tasksBody(TasksState(failed = true)))
    assertEquals(TasksBody.Empty, tasksBody(TasksState(loaded = true)))
    assertEquals(
      TasksBody.Rows,
      tasksBody(TasksState(loaded = true, groups = listOf(TaskGroup("Active", 1, listOf(TaskRow("t1", "x", "idle"))))))
    )
    assertEquals(
      TasksBody.Rows,
      tasksBody(TasksState(loaded = true, failed = true, groups = listOf(TaskGroup("Active", 1, emptyList()))))
    )
  }

  @Test
  fun theFooterNamesTheFinishedCountAndHiddenIsShownInBothViews() {
    assertEquals("Show all finished tasks (7)", tasksFooter(TasksState(loaded = true, finished = 7)))
    assertNull(tasksFooter(TasksState(loaded = true, all = true, finished = 7)))
    assertNull(tasksFooter(TasksState(loaded = true)))
    assertEquals("12 more tasks are not shown", tasksHidden(TasksState(hidden = 12)))
    assertEquals("1 more task is not shown", tasksHidden(TasksState(hidden = 1)))
    assertEquals("12 more tasks are not shown", tasksHidden(TasksState(all = true, hidden = 12)))
    assertNull(tasksHidden(TasksState(loaded = true)))
  }

  @Test
  fun aFailedFirstReadShowsTheFailureBodyAndRecovers() {
    var down = true
    val board = Board({ status(listOf(report)) }, tasksAnswer = { if (down) throw BoardError.Lost else tasksData() })
    val model = model(board)
    model.select(Tab.Tasks)
    runBlocking { model.loadTasks() }
    assertTrue(model.now().tasks.failed)
    assertFalse(model.now().tasks.loaded)
    assertEquals(TasksBody.Failed, tasksBody(model.now().tasks))
    assertNull(model.now().band)
    down = false
    runBlocking { model.loadTasks() }
    assertFalse(model.now().tasks.failed)
    assertTrue(model.now().tasks.loaded)
  }

  @Test
  fun aFailedReloadKeepsTheRowsAndSaysSoInTheBand() {
    var down = false
    val board = Board({ status(listOf(report)) }, tasksAnswer = { if (down) throw BoardError.Lost else tasksData() })
    val model = model(board)
    model.select(Tab.Tasks)
    runBlocking { model.loadTasks() }
    val kept = model.now().tasks
    down = true
    runBlocking { model.loadTasks() }
    val failed = model.now().tasks
    assertTrue(failed.failed)
    assertTrue(failed.loaded)
    assertEquals(kept.groups, failed.groups)
    assertEquals(TasksBody.Rows, tasksBody(failed))
    assertEquals("The Board's answer could not be read.", model.now().band?.title)
    down = false
    runBlocking { model.loadTasks() }
    assertFalse(model.now().tasks.failed)
  }

  @Test
  fun aFailedShowAllKeepsTheFiveRowsAndTheAction() {
    val board =
      Board(
        { status(listOf(report)) },
        tasksAnswer = { all -> if (all) throw BoardError.Lost else tasksData() }
      )
    val model = model(board)
    model.select(Tab.Tasks)
    runBlocking { model.loadTasks() }
    val kept = model.now().tasks
    runBlocking { model.loadTasks(all = true) }
    val failed = model.now().tasks
    assertFalse(failed.all)
    assertTrue(failed.failed)
    assertEquals(kept.groups, failed.groups)
    assertEquals("Show all finished tasks (7)", tasksFooter(failed))
    assertEquals(TasksBody.Rows, tasksBody(failed))
    assertTrue(model.now().band != null)
    runBlocking { model.loadTasks() }
    assertFalse(model.now().tasks.failed)
  }

  @Test
  fun thePollReadsTasksOnlyWhileTheTasksTabIsVisible() {
    val board = Board({ status(listOf(report)) })
    val model = model(board)
    model.select(Tab.Needs)
    runBlocking { model.refresh() }
    assertEquals(0, board.calls.count { it.startsWith("GET /api/v1/tasks") })
    model.select(Tab.Tasks)
    runBlocking { model.refresh() }
    assertEquals(1, board.calls.count { it.startsWith("GET /api/v1/tasks") })
    model.select(Tab.Chat)
    runBlocking { model.refresh() }
    assertEquals(1, board.calls.count { it.startsWith("GET /api/v1/tasks") })
  }

  @Test
  fun aTabsContentStaysWhenAnotherTabIsChosen() {
    val model = model(Board({ status(listOf(report)) }))
    model.select(Tab.Tasks)
    runBlocking { model.loadTasks() }
    val kept = model.now().tasks
    model.select(Tab.Needs)
    assertEquals(kept, model.now().tasks)
    model.select(Tab.Tasks)
    assertEquals(kept, model.now().tasks)
  }

  @Test
  fun theCountdownRoundsUpToTheSecondAndNeverShowsAPastDeadline() {
    assertNull(remaining(5_000, 5_000))
    assertNull(remaining(5_000, 9_000))
    assertEquals("0:01", remaining(1, 0))
    assertEquals("0:01", remaining(1_000, 0))
    assertEquals("0:02", remaining(1_001, 0))
    assertEquals("0:59", remaining(59_000, 0))
    assertEquals("1:00", remaining(60_000, 0))
    assertEquals("1:01", remaining(61_000, 0))
    assertEquals("999:00", remaining(999 * 60_000L, 0))
  }

  @Test
  fun aDeniedScreenDoesNotCountDownAgainUntilTheBoardSendsALaterDeadline() {
    val base = 1_700_000_000_000L
    var deny = base + 2_000
    var clock = base
    val board = Board({ status(listOf(blockedNeed(deny = Instant.ofEpochMilli(deny).toString())), supervisor = supervisor()) })
    val model = FleetModel(FLEET, null, board, { null }, { "12:41" }, 4_000, { clock })
    runBlocking {
      model.refresh()
      assertEquals("0:02", model.now().left)
      clock += 2_000
      assertNotNull(model.tickOnce())
      assertNull(model.now().left)
      assertNull(model.now().deadline?.let { remaining(it, clock) })
      model.refresh()
      assertNull(model.now().left)
      assertNull(model.now().deadline)
      clock = base
      model.refresh()
      assertNull(model.now().left)
      assertNull(model.now().deadline)
      clock = base + 2_000
      deny = clock + 90_000
      model.refresh()
      assertEquals("1:30", model.now().left)
    }
  }

  @Test
  fun aUsageLimitIsOneLineWithItsResetAndWhatItStopped() {
    val until = "2026-11-01T15:30:00Z"
    val known = Limit("claude", "anthropic", "2026-11-01T10:30:00Z", until, listOf("a3", "a5", "s1"))
    assertEquals(
      "claude is at its usage limit, resets at ${localTime(until)} · a3 a5 s1",
      limitLine(known)
    )
    assertEquals(
      "claude (work) is at its usage limit, resets at ${localTime(until)} · a3 a5 s1",
      limitLine(known.copy(account = "work"))
    )
    assertEquals(
      "copilot is at its usage limit, reset unknown",
      limitLine(Limit("copilot", "github", "2026-11-01T10:30:00Z"))
    )
  }

  @Test
  fun aHeldShareIsOneLineAndAnOpenOneIsNone() = runBlocking {
    val opens = "2026-12-30T00:00:00Z"
    val shares =
      """"shares":[{"harness":"claude","account":"studio","known":true,"held":true,"used":61,"open":60,"opens":"$opens","spare":"side","stopped":["a12","a15"]},""" +
        """{"harness":"claude","account":"side","known":true,"held":false,"used":5,"open":60,"stopped":[]}],"""
    val body = status(listOf()).body.replace(""""agent_state"""", shares + """"agent_state"""")
    val model = model(Board({ Raw(200, body) }))
    model.refresh()
    assertEquals(
      listOf("claude (studio) is at your own share, opens at ${localDay(opens)} · new workers start on claude (side) · a12 a15"),
      model.now().limits
    )
    assertTrue(Regex("(29|30|31) Dec \\d\\d:\\d\\d").matches(localDay(opens)!!))
    assertEquals("claude (side) is at your own share, opening time unknown", shareLine(Share("claude", "side", true)))
  }

  @Test
  fun aStatusReadsItsLimitsAndAnOlderBoardHasNone() {
    val json = Json { ignoreUnknownKeys = true }
    val base =
      """"agent_state":"idle","composer_hint":"","pill":"ready","line":"ready",""" +
        """"gauge":{"text":"","level":"","pct":0},"compactions":0,""" +
        """"needs":{"waiting":0,"more":0,"worst_count":0,"items":[]},""" +
        """"tasks":{"active":0,"inbox":0,"done":0,"abandoned":0},"projects":1"""
    assertTrue(json.decodeFromString(Status.serializer(), "{$base}").limits.isEmpty())
    val limits =
      json
        .decodeFromString(
          Status.serializer(),
          "{$base," +
            """"limits":[{"harness":"claude","provider":"anthropic","since":"2026-11-01T10:30:00Z","stopped":["a3"]}]}"""
        )
        .limits
    assertEquals(listOf("a3"), limits.single().stopped)
    assertNull(limits.single().until)
  }

  @Test
  fun aDecisionAnsweredElsewhereLosesItsAlertOnTheNextCompleteRead() = runBlocking {
    val shown = FakeTray("d1", "d2")
    val board = Board({ status(listOf(asked)) })
    tray(board, shown).refresh()
    assertEquals(setOf("d1"), shown.refs())
  }

  @Test
  fun noAlertIsRemovedAfterAPartialOrAFailedRead() = runBlocking {
    val shown = FakeTray("d2")
    tray(Board({ status(listOf(asked), more = 1) }), shown).refresh()
    tray(Board({ refused(502, "internal") }), shown).refresh()
    var reads = 0
    val dropped = Board({ if (reads++ == 0) status(emptyList()) else refused(502, "internal") })
    tray(dropped, shown).refresh()
    assertEquals(setOf("d2"), shown.refs())
  }

  @Test
  fun anAttemptAlertGoesOnlyAfterItsItemWasSeenWaiting() = runBlocking {
    val shown = FakeTray("a1")
    var items = emptyList<String>()
    val model = tray(Board({ status(items) }), shown)
    model.refresh()
    assertEquals(setOf("a1"), shown.refs())
    items = listOf(stuck)
    model.refresh()
    assertEquals(setOf("a1"), shown.refs())
    items = emptyList()
    model.refresh()
    assertEquals(emptySet<String>(), shown.refs())

    shown.posted["$FLEET/a1"] = 1L
    items = listOf(stuck)
    model.refresh()
    shown.posted["$FLEET/a1"] = 2L
    items = emptyList()
    model.refresh()
    assertEquals(setOf("a1"), shown.refs())
  }

  @Test
  fun aWorkerHiddenWhenASupervisorResumesKeepsItsAlert() = runBlocking {
    val shown = FakeTray("a1")
    var answer = status(listOf(stuck), supervisor = supervisorJson("interrupted", live = false, resumable = true))
    val model = tray(Board({ answer }), shown)
    model.refresh()
    answer = status(emptyList(), supervisor = supervisorJson())
    model.refresh()
    assertEquals(setOf("a1"), shown.refs())
  }

  @Test
  fun aWorkerSettledUnderARunningSupervisorLosesItsAlert() = runBlocking {
    val shown = FakeTray("a1")
    var answer = status(listOf(stuck), supervisor = supervisorJson())
    val model = tray(Board({ answer }), shown)
    model.refresh()
    answer = status(emptyList(), supervisor = supervisorJson())
    model.refresh()
    assertEquals(emptySet<String>(), shown.refs())
  }

  @Test
  fun aWorkerMissingFromOneReadKeepsItsAlert() = runBlocking {
    val shown = FakeTray("a1")
    var missing = 0
    val model = tray(Board({ status(if (missing-- == 1) emptyList() else listOf(stuck)) }), shown)
    model.refresh()
    missing = 2
    model.refresh()
    assertEquals(setOf("a1"), shown.refs())
  }

  @Test
  fun anAlertThatIsPostedAgainDuringTheReadStays() = runBlocking {
    val shown = FakeTray("d2")
    var reads = 0
    val board = Board({
      if (reads++ == 1) shown.posted["$FLEET/d2"] = 2L
      status(emptyList())
    })
    tray(board, shown).refresh()
    assertEquals(setOf("d2"), shown.refs())
  }

  @Test
  fun alertsThatNeedsCannotSettleStay() = runBlocking {
    val shown = FakeTray("a1", "supervisor", "unpaired", "runner:box")
    shown.posted["f999999999999/d2"] = 1L
    var items = listOf(written, blockedNeed())
    val model = tray(Board({ status(items) }), shown)
    model.refresh()
    items = emptyList()
    model.refresh()
    assertEquals(setOf("a1", "supervisor", "unpaired", "runner:box", "d2"), shown.refs())
  }

  @Test
  fun aLiveStatusEventRemovesASettledAlert() = runBlocking {
    val shown = FakeTray("d1")
    val board = Board({ status(emptyList()) })
    val model = tray(board, shown)
    model.reduce(LiveEvent(FLEET, "status", dataOf(status(emptyList()))))
    assertEquals(emptySet<String>(), shown.refs())
    model.reduce(LiveEvent(FLEET, "status", dataOf(status(emptyList()))))
    assertEquals(1, board.calls.size)
  }
}
