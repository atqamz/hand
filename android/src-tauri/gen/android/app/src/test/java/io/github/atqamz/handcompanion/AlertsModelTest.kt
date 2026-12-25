package io.github.atqamz.handcompanion

import java.util.TimeZone
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val FLEET = "f000000000004"

private val utc: TimeZone = TimeZone.getTimeZone("UTC")

private fun receipt(seq: Int, at: String, delay: Long?, slow: Boolean, fetched: String, acked: String) =
  """{"seq":$seq,"at":"$at","kind":"attempt.failed","ref":"a$seq","text":"a$seq failed: boom",""" +
    """"fetched_at":"$fetched","acked_at":"$acked","delay_seconds":${delay ?: "null"},"slow":$slow}"""

internal val alertsRows =
  listOf(
    receipt(4, "2026-11-24T09:59:00Z", null, false, "2026-11-24T09:59:02Z", ""),
    receipt(3, "2026-11-24T09:00:00Z", 95, true, "2026-11-24T09:00:03Z", "2026-11-24T09:01:35Z"),
    receipt(2, "2026-11-23T18:30:00Z", 4, false, "2026-11-23T18:30:01Z", "2026-11-23T18:30:04Z"),
    receipt(1, "2026-11-23T08:15:00Z", 4, false, "2026-11-23T08:15:01Z", "2026-11-23T08:15:04Z")
  )

internal fun alertsJson(rows: List<String> = alertsRows, stats: String = STATS) =
  """{"days":7,"slow_after_seconds":60,"stats":$stats,"alerts":${rows.joinToString(",", "[", "]")}}"""

internal const val STATS =
  """{"total":4,"unacked":1,"slow":1,"p50_seconds":4,"p95_seconds":95,"max_seconds":95}"""

internal const val EMPTY_STATS =
  """{"total":0,"unacked":0,"slow":0,"p50_seconds":null,"p95_seconds":null,"max_seconds":null}"""

internal val alertsData = boardJson.decodeFromString(AlertsData.serializer(), alertsJson())

private class AlertsBoard(
  private val features: List<String> = listOf("alerts", "events"),
  var alerts: () -> Raw = { Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c1","data":${alertsJson()}}""") }
) : Transport {
  val calls = CopyOnWriteArrayList<String>()

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    return when (path) {
      "/api/v1/meta" ->
        Raw(200, """{"version":1,"data":{"features":${features.joinToString(",", "[", "]") { "\"$it\"" }}}}""")
      "/api/v1/alerts" -> alerts()
      else -> Raw(404, """{"error":{"status":404,"code":"not_found","message":"not found"}}""")
    }
  }
}

class AlertsModelTest {
  @Test
  fun aReadChecksTheFeatureThenReadsTheAlertsOnly() = runBlocking {
    val board = AlertsBoard()
    val model = AlertsModel(FLEET, board)
    model.load()
    assertEquals(listOf("GET /api/v1/meta", "GET /api/v1/alerts"), board.calls.toList())
    assertFalse(model.state.value.loading)
    assertNull(model.state.value.problem)
    assertEquals(4, model.state.value.data!!.alerts.size)
  }

  @Test
  fun receiptsAreNewestFirstEvenWhenTheBoardSendsThemOldestFirst() = runBlocking {
    val board =
      AlertsBoard(
        alerts = {
          Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":${alertsJson(alertsRows.reversed())}}""")
        }
      )
    val model = AlertsModel(FLEET, board)
    model.load()
    assertEquals(listOf(4L, 3L, 2L, 1L), model.state.value.data!!.alerts.map { it.seq })
  }

  @Test
  fun theHeadCountsTheAlertsSaysWhatIsMissingAndTheUsualDelay() {
    assertEquals(AlertsHead("4 in 7 days", "1 not received", "usual delay 4s"), alertsHead(alertsData))
    val received =
      boardJson.decodeFromString(
        AlertsData.serializer(),
        alertsJson(stats = """{"total":5,"unacked":0,"slow":0,"p50_seconds":200,"p95_seconds":3700,"max_seconds":3700}""")
      )
    assertEquals(AlertsHead("5 in 7 days", null, "usual delay 3m20s"), alertsHead(received))
    val none = boardJson.decodeFromString(AlertsData.serializer(), alertsJson(emptyList(), EMPTY_STATS))
    assertEquals(AlertsHead("0 in 7 days", null, null), alertsHead(none))
  }

  @Test
  fun onlyALateOrAMissingAlertCarriesAMark() {
    val lines = alertsData.alerts.map { alertLine(it, utc) }
    assertEquals(listOf("not received", "1m35s late", null, null), lines.map { it.mark })
    assertEquals(listOf("09:59", "09:00", "18:30", "08:15"), lines.map { it.time })
    assertEquals(listOf("Tue 24 Nov", "Tue 24 Nov", "Mon 23 Nov", "Mon 23 Nov"), lines.map { it.day })
  }

  @Test
  fun aRowSaysTheKindInWordsAndDropsOnlyWhatItAlreadySays() {
    fun line(kind: String, ref: String, text: String) =
      alertLine(AlertReceipt(seq = 9, kind = kind, ref = ref, text = text), utc)
        .let { listOf(it.title, it.ref, it.detail, it.opens) }

    fun page(target: ThreadTarget) = AlertOpens.Page(target)

    assertEquals(
      listOf("Worker failed", "a4", "boom", page(ThreadTarget.Attempt("a4"))),
      line("attempt.failed", "a4", "a4 failed: boom")
    )
    assertEquals(
      listOf("Worker went quiet", "a3", "turn ended without a new report", page(ThreadTarget.Attempt("a3"))),
      line("attempt.quiet", "a3", "a3 quiet: turn ended without a new report")
    )
    assertEquals(
      listOf("Worker blocked", "a3", "no disk", page(ThreadTarget.Attempt("a3"))),
      line("attempt.blocked", "a3", "a3 blocked: no disk")
    )
    assertEquals(
      listOf("Worker blocked", "a3", "", page(ThreadTarget.Attempt("a3"))),
      line("attempt.blocked", "a3", "a3 blocked:")
    )
    assertEquals(
      listOf("Worker needs you", "a3", "needs you (r12): no disk", page(ThreadTarget.Attempt("a3"))),
      line("attempt.blocked", "a3", "a3 needs you (r12): no disk")
    )
    assertEquals(
      listOf("Worker needs you", "a3", "has a step for you (r14): review it", page(ThreadTarget.Attempt("a3"))),
      line("attempt.blocked", "a3", "a3 has a step for you (r14): review it")
    )
    assertEquals(
      listOf("Decision asked", "d12", "t40: Pick a version", page(ThreadTarget.Decision("d12"))),
      line("decision.asked", "d12", "t40 decision: Pick a version")
    )
    assertEquals(
      listOf("Supervisor needs you", "", "supervisor s3 blocked: a key", AlertOpens.Needs),
      line("supervisor.blocked", "supervisor", "supervisor s3 blocked: a key")
    )
    assertEquals(
      listOf("Runner unreachable", "", "Runner box unreachable since 09:00", AlertOpens.Needs),
      line("runner.unreachable", "runner:box", "Runner box unreachable since 09:00")
    )
    assertEquals(
      listOf("MCP server failing", "", "Shared MCP server x keeps failing", null),
      line("mcp.down", "mcp", "Shared MCP server x keeps failing")
    )
    assertEquals(
      listOf("Update failed", "", "the hourly update has failed", null),
      line("update.failed", "update", "the hourly update has failed")
    )
    assertEquals(listOf("Timer fired", "", "x1: later", null), line("timer.fired", "", "x1: later"))
  }

  @Test
  fun durationsReadLikeTheWebPage() {
    assertEquals("0s", alertDuration(0))
    assertEquals("59s", alertDuration(59))
    assertEquals("1m0s", alertDuration(60))
    assertEquals("1h0m0s", alertDuration(3600))
  }

  @Test
  fun aBoardWithoutTheAlertsFeatureIsTooOldAndReadsNothing() = runBlocking {
    val board = AlertsBoard(features = listOf("events"))
    val model = AlertsModel(FLEET, board)
    model.load()
    assertTrue(model.state.value.tooOld)
    assertNull(model.state.value.problem)
    assertNull(model.state.value.data)
    assertEquals(listOf("GET /api/v1/meta"), board.calls.toList())
  }

  @Test
  fun theBoardsSentenceForARefusedReadIsShownAsWritten() = runBlocking {
    val board =
      AlertsBoard(
        alerts = { Raw(400, """{"error":{"status":400,"code":"bad_request","message":"the board says no"}}""") }
      )
    val model = AlertsModel(FLEET, board)
    model.load()
    assertEquals("the board says no", model.state.value.problem)
    assertFalse(model.state.value.loading)
    assertNull(model.state.value.data)
  }

  @Test
  fun anUnreachableBoardAfterAReadKeepsTheRowsAndMarksThemStale() = runBlocking {
    val board = AlertsBoard()
    val model = AlertsModel(FLEET, board)
    model.load()
    board.alerts = { throw BoardError.Unreachable }
    model.load()
    assertEquals("The Board could not be reached.", model.state.value.problem)
    assertNotNull(model.state.value.data)
    assertEquals(4, model.state.value.data!!.alerts.size)
  }

  @Test
  fun aRetryAfterAFailureClearsTheProblem() = runBlocking {
    val board = AlertsBoard(alerts = { throw BoardError.TimedOut })
    val model = AlertsModel(FLEET, board)
    model.load()
    assertEquals("The Board did not answer in time.", model.state.value.problem)
    board.alerts = { Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":${alertsJson(emptyList(), EMPTY_STATS)}}""") }
    model.load()
    assertNull(model.state.value.problem)
    assertTrue(model.state.value.data!!.alerts.isEmpty())
  }

  @Test
  fun anUnpairedCompanionIsToldSoNotGivenAnError() = runBlocking {
    val model = AlertsModel(FLEET, AlertsBoard(alerts = { throw BoardError.Unpaired }))
    model.load()
    assertTrue(model.state.value.unpaired)
    assertNull(model.state.value.problem)
  }

  @Test
  fun anUnreachableBoardAfterATooOldHostDrawsNoTooOldSentence() = runBlocking {
    var fail = false
    val old = AlertsBoard(features = listOf("events"))
    val model =
      AlertsModel(
        FLEET,
        { fleet, post, path, csrf, body ->
          if (fail) throw BoardError.Unreachable
          old.request(fleet, post, path, csrf, body)
        }
      )
    model.load()
    assertTrue(model.state.value.tooOld)
    fail = true
    model.load()
    assertFalse(model.state.value.tooOld)
    assertEquals("The Board could not be reached.", model.state.value.problem)
  }

  @Test
  fun anUnreachableBoardAfterAnUnpairedReadDrawsNoUnpairedFrame() = runBlocking {
    val board = AlertsBoard(alerts = { throw BoardError.Unpaired })
    val model = AlertsModel(FLEET, board)
    model.load()
    assertTrue(model.state.value.unpaired)
    board.alerts = { throw BoardError.Unreachable }
    model.load()
    assertFalse(model.state.value.unpaired)
    assertEquals("The Board could not be reached.", model.state.value.problem)
  }
}
