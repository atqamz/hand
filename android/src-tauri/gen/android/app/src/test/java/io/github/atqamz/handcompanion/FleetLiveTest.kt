package io.github.atqamz.handcompanion

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val FLEET = "f000000000003"

private const val REPORT =
  """{"kind":"report","ref":"r1","word":"REPORT","tone":"neutral","title":"Done","report":"r1"}"""

private fun blocked(deny: String) =
  """{"kind":"blocked","ref":"s1","title":"Allow Bash?","word":"BLOCKED","tone":"fail",""" +
    """"deny_at":"$deny"}"""

private fun statusData(items: String = REPORT, now: String? = null, waiting: Int = 1) =
  """{${now?.let { """"now":"$it",""" } ?: ""}""" +
    """"agent_state":"idle","composer_hint":"","pill":"ready","line":"ready",""" +
    """"gauge":{"text":"","level":"","pct":0},"compactions":0,""" +
    """"needs":{"waiting":$waiting,"more":0,"worst_count":1,"items":[$items]},""" +
    """"tasks":{"active":0,"inbox":0,"done":0,"abandoned":0},"projects":1}"""

private fun statusAnswer(items: String = REPORT) =
  Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":""" +
      statusData(items) +
      "}"
  )

private class LiveBoard(
  private val features: List<String> = listOf("events"),
  private val answer: () -> Raw = { statusAnswer() }
) : Transport {
  val calls = CopyOnWriteArrayList<String>()
  var liveStarted = false
  @Volatile var liveStarts = 0
  @Volatile var liveStopped = 0
  @Volatile var metaFails = 0
  @Volatile var finished = 0
  @Volatile var held: CountDownLatch? = null
  val asked = CountDownLatch(1)
  val started = CompletableDeferred<Unit>()

  override fun request(
    fleet: String,
    post: Boolean,
    path: String,
    csrf: String?,
    body: String?
  ): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    return when {
      path == "/api/v1/meta" && metaFails > 0 -> {
        metaFails--
        throw BoardError.Lost
      }
      path == "/api/v1/meta" ->
        Raw(
          200,
          """{"version":1,"generated_at":"x","data":{"version":"9.9.9","features":""" +
            features.joinToString(",", "[", "]") { "\"$it\"" } +
            "}}"
        )
      path.startsWith("/api/v1/status") -> answer()
      path == "/api/v1/tasks" -> tasksAnswer(false)
      path == "/api/v1/tasks?all=1" -> tasksAnswer(true)
      else -> Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{}}""")
    }
  }

  private fun tasksAnswer(all: Boolean): Raw {
    val count = finished
    held?.let {
      held = null
      asked.countDown()
      it.await(10, TimeUnit.SECONDS)
    }
    return Raw(
      200,
      """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":""" +
        """{"all":$all,"hidden":0,"finished_count":$count,"groups":""" +
        """[{"name":"Active","count":1,"tasks":""" +
        """[{"ref":"t40","title":"Follow the stream","state":"running"}]}]}}"""
    )
  }

  fun statusReads() = calls.count { it.startsWith("GET /api/v1/status") }
}

private fun rfc3339(millis: Long): String =
  SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.ROOT)
    .apply { timeZone = TimeZone.getTimeZone("UTC") }
    .format(Date(millis))

private fun model(
  board: LiveBoard,
  bus: LiveBus = LiveBus(8),
  nowMillis: () -> Long = { System.currentTimeMillis() },
  slowMillis: Long = 5_000
) =
  FleetModel(
    FLEET,
    "atlas",
    board,
    { "4d92…6ed6" },
    { "12:41" },
    nowMillis = nowMillis,
    bus = bus,
    pollMillis = 20,
    startLive = {
      board.liveStarted = true
      board.liveStarts++
      board.started.complete(Unit)
    },
    stopLive = {
      board.liveStopped++
    },
    slowMillis = slowMillis
  )

private suspend fun awaitFailures(model: FleetModel, count: Int) {
  withTimeout(5_000) { model.liveFailures.first { it == count } }
}

private suspend fun awaitQuiet(board: LiveBoard) {
  var last = -1
  withTimeout(5_000) {
    while (board.calls.size != last) {
      last = board.calls.size
      delay(150)
    }
  }
}

private suspend fun awaitStream(board: LiveBoard, bus: LiveBus) {
  withTimeout(5_000) { board.started.await() }
  withTimeout(5_000) { bus.linkSubscribers.first { it > 0 } }
  withTimeout(5_000) { bus.eventSubscribers.first { it > 0 } }
}

class FleetLiveTest {
  @Test
  fun anInlineStatusReplacesTheStateWithoutARead() = runBlocking {
    val board = LiveBoard()
    val model = model(board)
    model.reduce(LiveEvent(FLEET, "status", statusData()))
    val state = model.state.value
    assertEquals(1, state.waiting)
    assertEquals("atlas", state.name)
    assertEquals(Tab.Tasks, state.tab)
    assertTrue(state.loaded)
    assertEquals(Badge("ready", Tone.Pass), state.pill)
    assertTrue(board.calls.isEmpty())
  }

  @Test
  fun theMachinesOfAStatusReachTheState() = runBlocking {
    val model = model(LiveBoard())
    val machines = """"machines":[{"name":"attic","state":"unreachable","working":2,"open_orders":1,"last_seen":"2026-11-09T11:02:00Z","needs_update":true}]"""
    model.reduce(LiveEvent(FLEET, "status", statusData().dropLast(1) + ",$machines}"))
    assertEquals(listOf(Machine("attic", "unreachable", 2, 1, "2026-11-09T11:02:00Z", true)), model.state.value.machines)
  }

  @Test
  fun aHelloNamesTheFleet() = runBlocking {
    val model = model(LiveBoard())
    model.reduce(
      LiveEvent(FLEET, "hello", """{"version":1,"fleet":{"id":"$FLEET","name":"hand"}}""")
    )
    assertEquals("hand", model.state.value.name)
  }

  @Test
  fun aStatusResyncRereadsTheVisibleScreen() = runBlocking {
    val board = LiveBoard()
    val model = model(board)
    model.select(Tab.Needs)
    model.reduce(LiveEvent(FLEET, "resync", """{"topics":["status"]}"""))
    assertEquals(listOf("GET /api/v1/status"), board.calls)
    assertTrue(model.state.value.loaded)
  }

  @Test
  fun aResyncForAnotherScreenReadsNothing() = runBlocking {
    val board = LiveBoard()
    val model = model(board)
    model.reduce(LiveEvent(FLEET, "resync", """{"topics":["tasks"]}"""))
    model.reduce(LiveEvent(FLEET, "touched", """{"topics":["tasks"],"tasks":["t4"]}"""))
    assertTrue(board.calls.isEmpty())
  }

  @Test
  fun aTasksHintRereadsTheOpenTasksTab() = runBlocking {
    val board = LiveBoard()
    val model = model(board)
    model.select(Tab.Tasks)
    model.reduce(LiveEvent(FLEET, "touched", """{"topics":["tasks"],"tasks":["t40"]}"""))
    assertEquals(listOf("GET /api/v1/tasks"), board.calls)
    assertEquals(
      listOf("t40"),
      model.state.value.tasks.groups.flatMap { it.tasks }.map { it.ref }
    )
  }

  @Test
  fun aTasksResyncWithStatusReadsBothOnce() = runBlocking {
    val board = LiveBoard()
    val model = model(board)
    model.select(Tab.Tasks)
    model.reduce(LiveEvent(FLEET, "resync", """{"topics":["status","tasks"]}"""))
    assertEquals(listOf("GET /api/v1/status", "GET /api/v1/tasks"), board.calls)
  }

  @Test
  fun aHostWithoutTheFeaturePollsInsteadOfOpeningAStream() = runBlocking {
    val board = LiveBoard(features = listOf("fleets", "pair"))
    val model = model(board)
    model.select(Tab.Needs)
    val job = launch(Dispatchers.Default) { model.run() }
    withTimeout(5_000) { while (board.statusReads() < 3) delay(10) }
    job.cancelAndJoin()
    assertFalse(board.liveStarted)
    assertEquals("GET /api/v1/meta", board.calls[1])
    assertTrue(board.statusReads() >= 3)
  }

  @Test
  fun threeFailedStreamsArePolledUntilTheStreamIsBack() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    model.select(Tab.Needs)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    repeat(3) { index ->
      bus.link(FLEET, "reconnecting", 1_700_000_000_000)
      awaitFailures(model, index + 1)
    }
    withTimeout(5_000) { while (board.statusReads() < 4) delay(10) }
    assertEquals(0, board.liveStopped)
    bus.link(FLEET, "live", 0)
    awaitQuiet(board)
    assertEquals(0, board.liveStopped)
    job.cancelAndJoin()
    assertEquals(1, board.liveStopped)
  }

  @Test
  fun aFlappingStreamIsPolledAfterThreeFailedConnections() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    repeat(3) { index ->
      bus.link(FLEET, "live", 1_700_000_000_000)
      bus.link(FLEET, "reconnecting", 1_700_000_000_000)
      awaitFailures(model, index + 1)
    }
    withTimeout(5_000) { while (board.statusReads() < 4) delay(10) }
    assertEquals(0, board.liveStopped)
    job.cancelAndJoin()
  }

  @Test
  fun aRemovedPairingEndsThePollingOfADownStream() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    repeat(3) { index ->
      bus.link(FLEET, "reconnecting", 1_700_000_000_000)
      awaitFailures(model, index + 1)
    }
    withTimeout(5_000) { while (board.statusReads() < 3) delay(10) }
    bus.link(FLEET, "unpaired", 0)
    withTimeout(5_000) { job.join() }
    assertTrue(model.state.value.unpaired)
    assertEquals(1, board.liveStopped)
  }

  @Test
  fun aDroppedStreamRereadsTheOpenTasksWhenItIsBack() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    model.select(Tab.Tasks)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    val before = board.calls.count { it == "GET /api/v1/tasks" }
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    bus.link(FLEET, "live", 0)
    withTimeout(5_000) {
      while (board.calls.count { it == "GET /api/v1/tasks" } == before) delay(10)
    }
    job.cancelAndJoin()
  }

  @Test
  fun aTasksReadOnItsWayWhenTheStreamReturnsIsReadAgain() = runBlocking<Unit> {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    model.select(Tab.Tasks)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    val release = CountDownLatch(1)
    board.held = release
    try {
      repeat(3) { bus.link(FLEET, "reconnecting", 1_700_000_000_000) }
      assertTrue(board.asked.await(5, TimeUnit.SECONDS))
      board.finished = 7
      bus.link(FLEET, "live", 0)
      delay(200)
      release.countDown()
      withTimeout(5_000) { model.state.first { it.tasks.finished == 7 } }
    } finally {
      release.countDown()
      job.cancelAndJoin()
    }
  }

  @Test
  fun aStreamClosedWithTheFleetIsDown() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "live", 0)
    job.cancelAndJoin()
    assertTrue(bus.stream(FLEET).down)
  }

  @Test
  fun aFailedFirstReadOfTheFeaturesStillOpensTheStream() = runBlocking {
    val board = LiveBoard()
    board.metaFails = 1
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    assertTrue(board.liveStarted)
    job.cancelAndJoin()
  }

  @Test
  fun aLinkForAnotherFleetDoesNotTouchTheModel() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    val other = "f999999999999"
    bus.link(other, "unpaired", 0)
    bus.link(other, "reconnecting", 1_700_000_000_000)
    bus.link(other, "stopped", 0)
    delay(200)
    assertFalse(model.state.value.unpaired)
    assertNull(model.state.value.band)
    assertEquals(1, board.statusReads())
    assertEquals(0, board.liveStopped)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    withTimeout(5_000) { model.state.first { it.band != null } }
    assertEquals("Reconnecting…", model.state.value.band?.title)
    job.cancelAndJoin()
  }

  @Test
  fun aStatusBetweenReconnectsKeepsTheStreamLive() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 1)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 2)
    bus.link(FLEET, "live", 0)
    bus.publish(FLEET, "status", statusData(waiting = 0))
    withTimeout(5_000) { model.state.first { it.waiting == 0 } }
    assertEquals(0, model.liveFailures.value)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 1)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 2)
    delay(200)
    assertEquals(0, board.liveStopped)
    assertEquals(1, board.statusReads())
    job.cancelAndJoin()
  }

  @Test
  fun aStatusResyncBetweenReconnectsKeepsTheStreamLive() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 1)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 2)
    bus.publish(FLEET, "resync", """{"topics":["status"]}""")
    awaitFailures(model, 0)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 1)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    awaitFailures(model, 2)
    delay(200)
    assertEquals(0, board.liveStopped)
    job.cancelAndJoin()
  }

  @Test
  fun aHealthyStreamWithThreeReconnectsDoesNotFallBack() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    for (waiting in 0..2) {
      bus.link(FLEET, "reconnecting", 1_700_000_000_000)
      awaitFailures(model, 1)
      bus.publish(FLEET, "status", statusData(waiting = waiting))
      withTimeout(5_000) { model.state.first { it.waiting == waiting } }
      awaitFailures(model, 0)
    }
    assertEquals(0, board.liveStopped)
    assertEquals(1, board.statusReads())
    job.cancelAndJoin()
  }

  @Test
  fun aStoppedStreamIsPolledAndStartedAgain() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "stopped", 0)
    withTimeout(5_000) { while (board.statusReads() < 3 || board.liveStarts < 2) delay(10) }
    job.cancelAndJoin()
    assertEquals(1, board.liveStopped)
  }

  @Test
  fun theBlockedCountdownUsesTheBoardsClock() = runBlocking {
    val phone = 1_700_000_000_000L
    val boardNow = phone + 60_000
    val model = model(LiveBoard(), nowMillis = { phone })
    model.reduce(
      LiveEvent(
        FLEET,
        "status",
        statusData(blocked(rfc3339(boardNow + 60_000)), now = rfc3339(boardNow))
      )
    )
    assertEquals("1:00", model.state.value.left)
  }

  @Test
  fun anUnpairedStreamStopsWithoutFallingBackToThePoll() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "unpaired", 0)
    withTimeout(10_000) { model.state.first { it.unpaired } }
    val reads = board.statusReads()
    delay(100)
    job.cancelAndJoin()
    assertTrue(model.state.value.unpaired)
    assertEquals(reads, board.statusReads())
    assertEquals(1, board.liveStopped)
  }

  @Test
  fun aHostThatStopsAnsweringReadsAsUnreachableNotUnpairedAndRecoversWhenLive() = runBlocking {
    val board = LiveBoard()
    val bus = LiveBus(8)
    val model = model(board, bus, slowMillis = 100)
    val job = launch(Dispatchers.Default) { model.run() }
    awaitStream(board, bus)
    bus.link(FLEET, "reconnecting", 1_700_000_000_000)
    withTimeout(5_000) { model.state.first { it.band?.title == "Reconnecting…" } }
    assertTrue(model.state.value.reachable)
    withTimeout(5_000) {
      model.state.first { it.band?.title?.startsWith("Can't reach 4d92…6ed6 since") == true }
    }
    assertFalse(model.state.value.unpaired)
    assertFalse(model.state.value.reachable)
    assertEquals(Body.Tasks, body(model.state.value))
    bus.link(FLEET, "live", 0)
    withTimeout(5_000) { model.state.first { it.band == null } }
    assertTrue(model.state.value.reachable)
    assertFalse(model.state.value.unpaired)
    job.cancelAndJoin()
  }

  @Test
  fun statusEventsApplyInTheOrderTheyArrive() = runBlocking {
    val model = model(LiveBoard())
    val seen = mutableListOf<Int>()
    for (waiting in listOf(1, 3, 2, 0)) {
      model.reduce(LiveEvent(FLEET, "status", statusData(items = if (waiting == 0) "" else REPORT, waiting = waiting)))
      seen += model.state.value.waiting
    }
    assertEquals(listOf(1, 3, 2, 0), seen)
  }
}
