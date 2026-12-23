package io.github.atqamz.handcompanion

import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Test

private const val FLEET = "f000000000003"

private const val ATTEMPT =
  """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":""" +
    """{"attempt":{"ref":"a62","task":"t40","harness":"codex","status":"exited",""" +
    """"created_at":"2026-11-11T11:10:00Z"},""" +
    """"task":{"ref":"t40","title":"Pin","project":"hand","status":"active"},"state":"idle"}}"""

private class LivePageBoard : Transport {
  val calls = CopyOnWriteArrayList<String>()
  @Volatile var removed = false
  @Volatile var answer: (String) -> Raw? = { null }

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    calls += path
    if (path == "/api/v1/meta") {
      return Raw(200, """{"version":1,"data":{"features":["events"]}}""")
    }
    if (removed) throw BoardError.Unpaired
    answer(path)?.let { return it }
    if (path.startsWith("/api/v1/attempt/")) return Raw(200, ATTEMPT)
    return Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{}}""")
  }

  fun reads(route: String) = calls.count { it.startsWith("/api/v1/$route") }
}

private object LiveDrafts : ComposerDrafts {
  override fun read(fleet: String, now: Long) = ""

  override fun write(fleet: String, text: String, now: Long) = Unit

  override fun readUnsure(fleet: String): UnsureSend? = null

  override fun writeUnsure(fleet: String, sent: UnsureSend?) = Unit

  override fun readFiles(fleet: String, now: Long) = emptyList<Attached>()

  override fun writeFiles(fleet: String, files: List<Attached>, now: Long) = Unit
}

private class LivePage(val route: String, val run: (LivePageBoard, LiveBus, Long) -> suspend () -> Unit)

private val LIVE_PAGES =
  listOf(
    LivePage("timeline") { board, bus, poll ->
      val model = ChatModel(FLEET, board, LiveDrafts, bus, poll)
      suspend { model.run() }
    },
    LivePage("task/") { board, bus, poll ->
      val model = TaskModel(FLEET, "t40", board, bus, poll)
      suspend { model.run() }
    },
    LivePage("report/") { board, bus, poll ->
      val model = ReportModel(FLEET, "r1", board, bus, poll)
      suspend { model.run() }
    },
    LivePage("attempt/") { board, bus, poll ->
      val model = AttemptModel(FLEET, "a62", board, bus, poll)
      suspend { model.run() }
    }
  )

private suspend fun eventually(what: String, check: () -> Boolean) {
  try {
    withTimeout(5_000) { while (!check()) delay(5) }
  } catch (_: kotlinx.coroutines.TimeoutCancellationException) {
    throw AssertionError(what)
  }
}

private suspend fun settled(board: LivePageBoard, route: String): Int {
  var last = -1
  withTimeout(5_000) {
    while (board.reads(route) != last) {
      last = board.reads(route)
      delay(150)
    }
  }
  return last
}

private fun entry(n: Int) =
  """{"key":"k$n","role":"supervisor","at":"2026-11-01T04:4$n:00Z","text":"reply $n","ref":"s1"}"""

private fun timelineEvent(snapshot: Boolean, from: Int, n: Int) =
  """{"snapshot":$snapshot,"from":$from,"to":$n,"older":0,"live":true,"entries":[${entry(n)}]}"""

private fun eachPage(
  poll: Long,
  down: Boolean = false,
  check: suspend (LivePage, LivePageBoard, LiveBus) -> Unit
) =
  LIVE_PAGES.forEach { page ->
    runBlocking {
      val board = LivePageBoard()
      val bus = LiveBus(8)
      if (down) bus.link(FLEET, "reconnecting", 1)
      val run = page.run(board, bus, poll)
      val job = launch(Dispatchers.Default) { run() }
      try {
        withTimeout(5_000) { bus.eventSubscribers.first { it > 0 } }
        check(page, board, bus)
      } finally {
        job.cancelAndJoin()
      }
    }
  }

class LivePageRecoveryTest {
  @Test
  fun aPagePollsWhileTheStreamIsDownAndStopsWhenItIsBack() =
    eachPage(20) { page, board, bus ->
      repeat(3) { bus.link(FLEET, "reconnecting", 1) }
      eventually("${page.route} is not polled") { board.reads(page.route) >= 3 }
      bus.link(FLEET, "live", 0)
      val after = settled(board, page.route)
      delay(200)
      assertEquals(page.route, after, board.reads(page.route))
    }

  @Test
  fun aPageReadsWhatItMissedWhenTheStreamIsBack() =
    eachPage(60_000) { page, board, bus ->
      assertEquals(page.route, 1, board.reads(page.route))
      bus.link(FLEET, "reconnecting", 1)
      bus.link(FLEET, "live", 0)
      eventually("${page.route} is not read again") { board.reads(page.route) == 2 }
      assertEquals(page.route, 2, settled(board, page.route))
    }

  @Test
  fun aPageOpenedWhileTheStreamIsDownReadsOnceMoreWhenItIsBack() =
    eachPage(60_000, down = true) { page, board, bus ->
      assertEquals(page.route, 1, settled(board, page.route))
      bus.link(FLEET, "live", 0)
      eventually("${page.route} is not read again") { board.reads(page.route) == 2 }
      assertEquals(page.route, 2, settled(board, page.route))
    }

  @Test
  fun aLateChatAnswerDoesNotTakeANewReplyAway() = runBlocking {
    val asked = CountDownLatch(1)
    val release = CountDownLatch(1)
    val board = LivePageBoard()
    board.answer = { path ->
      if (!path.startsWith("/api/v1/timeline")) null
      else {
        if (board.reads("timeline") == 2) {
          asked.countDown()
          release.await(10, TimeUnit.SECONDS)
        }
        Raw(
          200,
          """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c","data":""" +
            """{"live":true,"older":0,"entries":[${entry(1)}]}}"""
        )
      }
    }
    val bus = LiveBus(8)
    val model = ChatModel(FLEET, board, LiveDrafts, bus, 60_000)
    val job = launch(Dispatchers.Default) { model.run() }
    try {
      withTimeout(5_000) { bus.eventSubscribers.first { it > 0 } }
      bus.link(FLEET, "reconnecting", 1)
      bus.link(FLEET, "live", 0)
      eventually("timeline is not read again") { asked.count == 0L }
      bus.publish(FLEET, "timeline", timelineEvent(true, 0, 1))
      bus.publish(FLEET, "timeline", timelineEvent(false, 1, 2))
      eventually("the new reply is not shown") { model.state.value.page.size == 2 }
      release.countDown()
      delay(300)
      assertEquals(listOf("reply 2", "reply 1"), model.state.value.page.map { it.entry.text })
    } finally {
      release.countDown()
      job.cancelAndJoin()
    }
  }

  @Test
  fun aRemovedPairingEndsThePolling() =
    eachPage(20) { page, board, bus ->
      board.removed = true
      bus.link(FLEET, "unpaired", 0)
      eventually("${page.route} is not told") { board.reads(page.route) >= 2 }
      val after = settled(board, page.route)
      delay(200)
      assertEquals(page.route, after, board.reads(page.route))
    }
}
