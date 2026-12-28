package io.github.atqamz.handcompanion

import android.content.SharedPreferences
import androidx.compose.ui.text.TextRange
import java.util.TimeZone
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.onSubscription
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertTrue
import org.junit.Test

private const val FLEET = "f00000000e0aa"
private const val CURSOR = "ZjAwMDAwMDAwZTBhYQBlODY3ZDUzN2E0YjczOTA0.cIX06aoaYFODA1bgziyMag"
private val UTC: TimeZone = TimeZone.getTimeZone("UTC")

private fun golden(name: String): String =
  checkNotNull(ChatModelTest::class.java.classLoader?.getResource("api/$name.json")).readText()

private fun refused(status: Int, code: String, message: String) =
  Raw(status, """{"error":{"status":$status,"code":"$code","message":"$message"}}""")

private fun envelope(data: String) =
  """{"version":1,"fleet":{"id":"$FLEET","name":"golden"},"cursor":"$CURSOR","data":$data}"""

private fun entry(
  key: String,
  role: String,
  at: String,
  text: String,
  no: Int = 0,
  input: Long = 0,
  ref: String = "",
  delivery: String = "",
  delivered: String = "",
  queued: Boolean = false
) =
  """{"key":"$key","role":"$role","at":"$at","text":"$text","no":$no,"input":$input,"ref":"$ref","delivery":"$delivery","delivered":"$delivered","queued":$queued}"""

private fun timeline(older: Int, vararg entries: String) =
  envelope("""{"live":true,"older":$older,"entries":[${entries.joinToString(",")}]}""")

private fun deliveredEntry(): String {
  val data = boardJson.parseToJsonElement(golden("message-delivered")).jsonObject.getValue("data")
  return data.jsonObject.getValue("entries").jsonArray
    .first { it.jsonObject["input"]?.jsonPrimitive?.longOrNull == 1L }
    .toString()
}

private class ComposingDrafts(initial: Map<String, Pair<String, Long>> = emptyMap()) : ComposerDrafts {
  val saved = mutableMapOf<String, Pair<String, Long>>()
  var writes = 0

  init {
    saved.putAll(initial)
  }

  override fun read(fleet: String, now: Long) = saved[fleet]?.first.orEmpty()

  override fun write(fleet: String, text: String, now: Long) {
    writes++
    if (text.isEmpty()) {
      saved.remove(fleet)
      unsure.remove(fleet)
    } else {
      saved[fleet] = text to now
    }
  }

  val unsure = mutableMapOf<String, UnsureSend>()

  override fun readUnsure(fleet: String) = unsure[fleet]

  override fun writeUnsure(fleet: String, sent: UnsureSend?) {
    if (sent == null) unsure.remove(fleet) else unsure[fleet] = sent
  }

  val files = mutableMapOf<String, List<Attached>>()

  override fun readFiles(fleet: String, now: Long) = files[fleet].orEmpty()

  override fun writeFiles(fleet: String, files: List<Attached>, now: Long) {
    if (files.isEmpty()) this.files.remove(fleet) else this.files[fleet] = files
  }

  fun text(fleet: String = FLEET) = saved[fleet]?.first.orEmpty()
}

private class ChatBoard(
  var timelineAnswer: (String?) -> Raw = { Raw(200, golden("timeline")) },
  var olderAnswer: (Int) -> Raw = { Raw(200, timeline(70)) },
  var messageAnswer: (String?) -> Raw = { Raw(200, golden("message-sent")) },
  private val features: List<String> = listOf("events"),
  private val readGate: CompletableDeferred<Unit>? = null,
  private val gateAfter: Int = 0
) : Transport {
  private val reads = AtomicInteger()
  val calls = CopyOnWriteArrayList<String>()
  val posts = CopyOnWriteArrayList<String?>()

  override fun request(
    fleet: String,
    post: Boolean,
    path: String,
    csrf: String?,
    body: String?
  ): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    return when {
      post -> {
        posts += body
        messageAnswer(body)
      }
      path.startsWith("/api/v1/timeline?before=") ->
        olderAnswer(path.substringAfter("before=").toInt())
      path.startsWith("/api/v1/timeline") -> {
        val since = path.substringAfter("since=", "").takeIf { "since=" in path }
        val count = reads.incrementAndGet()
        if (readGate != null && count > gateAfter) {
          kotlinx.coroutines.runBlocking { readGate.await() }
        }
        timelineAnswer(since)
      }
      path == "/api/v1/meta" ->
        Raw(
          200,
          """{"version":1,"data":{"features":${features.joinToString(",", "[", "]") { "\"$it\"" }}}}"""
        )
      path == "/api/v1/session" ->
        Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"golden"},"data":{"csrf":"tok"}}""")
      else -> Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"golden"},"data":{}}""")
    }
  }

  fun reads() = reads.get()
}

private fun model(
  board: ChatBoard,
  bus: LiveBus = LiveBus(32),
  now: Long = 1_760_000_000_000,
  drafts: ComposerDrafts = ComposingDrafts(),
  draftMillis: Long = DRAFT_MILLIS
) = ChatModel(FLEET, board, drafts, bus, 5_000, { now }, draftMillis)

private fun timelineReads(board: ChatBoard) =
  board.calls.filter { it.startsWith("GET /api/v1/timeline") }

private suspend fun eventually(what: String, check: () -> Boolean) {
  withTimeout(5_000) {
    while (!check()) delay(5)
  }
}

private class MemoryPrefs(initial: Map<String, String> = emptyMap()) : SharedPreferences {
  val values = initial.toMutableMap<String, Any?>()

  override fun getAll(): MutableMap<String, *> = values.toMutableMap()

  override fun getString(key: String, defValue: String?) = values[key] as? String ?: defValue

  override fun contains(key: String) = key in values

  override fun edit(): SharedPreferences.Editor = MemoryEditor(values)

  override fun getStringSet(key: String, defValues: MutableSet<String>?): MutableSet<String>? = TODO()

  override fun getInt(key: String, defValue: Int): Int = TODO()

  override fun getLong(key: String, defValue: Long): Long = TODO()

  override fun getFloat(key: String, defValue: Float): Float = TODO()

  override fun getBoolean(key: String, defValue: Boolean): Boolean = TODO()

  override fun registerOnSharedPreferenceChangeListener(
    listener: SharedPreferences.OnSharedPreferenceChangeListener
  ) = TODO()

  override fun unregisterOnSharedPreferenceChangeListener(
    listener: SharedPreferences.OnSharedPreferenceChangeListener
  ) = TODO()
}

private class MemoryEditor(private val target: MutableMap<String, Any?>) : SharedPreferences.Editor {
  private val puts = mutableMapOf<String, String>()
  private val removed = mutableSetOf<String>()

  override fun putString(key: String, value: String?) = apply {
    removed -= key
    puts[key] = value.orEmpty()
  }

  override fun remove(key: String) = apply {
    puts -= key
    removed += key
  }

  override fun apply() {
    removed.forEach { target -= it }
    target.putAll(puts)
  }

  override fun commit(): Boolean = true.also { apply() }

  override fun putStringSet(key: String, values: MutableSet<String>?): SharedPreferences.Editor = TODO()

  override fun putInt(key: String, value: Int): SharedPreferences.Editor = TODO()

  override fun putLong(key: String, value: Long): SharedPreferences.Editor = TODO()

  override fun putFloat(key: String, value: Float): SharedPreferences.Editor = TODO()

  override fun putBoolean(key: String, value: Boolean): SharedPreferences.Editor = TODO()

  override fun clear(): SharedPreferences.Editor = TODO()
}

class ChatModelTest {
  @Test
  fun theGoldenAnswerMapsEveryFieldItReads() = runBlocking {
    val chat = model(ChatBoard())
    chat.load()
    val state = chat.state.value
    assertTrue(state.live)
    assertEquals(0, state.before)
    assertEquals(3, state.to)
    assertEquals("", state.note)
    val working = state.working ?: error("no working")
    assertEquals("s1", working.ref)
    assertEquals("2026-11-01T04:40:00Z", working.since)
    assertEquals("since the turn began", working.on)
    assertEquals("2026-11-01T04:41:00Z", working.last)
    assertEquals(3, state.page.size)
    assertEquals(
      listOf(
        "supervisor@2026-11-01T04:41:00Z",
        "hand@2026-11-01T04:40:00Z",
        "operator@2026-11-01T04:40:00Z"
      ),
      state.page.map { it.key }
    )
    val supervisor = state.page[0].entry
    assertEquals("supervisor", supervisor.role)
    assertEquals("All good.", supervisor.text)
    assertEquals(2, supervisor.no)
    assertEquals("s1", supervisor.ref)
    assertEquals("sonnet low", supervisor.model)
    assertEquals("hand", state.page[1].entry.role)
    assertEquals("s1 started · claude sonnet low", state.page[1].entry.text)
    assertEquals("operator", state.page[2].entry.role)
    assertEquals("status?", state.page[2].entry.text)
    assertEquals(ChatBody.Content, chatBody(state))
  }

  @Test
  fun oneReadOnOpenAndTheCursorOnTheNext() = runBlocking {
    val board =
      ChatBoard(timelineAnswer = { since ->
        if (since == null) Raw(200, golden("timeline")) else Raw(304, "")
      })
    val chat = model(board)
    chat.load()
    chat.load()
    assertEquals(
      listOf("GET /api/v1/timeline", "GET /api/v1/timeline?since=$CURSOR"),
      timelineReads(board)
    )
    assertEquals(3, chat.state.value.page.size)
    assertFalse(chat.state.value.loading)
  }

  @Test
  fun aBadCursorIsDroppedAndTheReadRepeatsWithoutIt() = runBlocking {
    val board =
      ChatBoard(timelineAnswer = { since ->
        when (since) {
          null -> Raw(200, golden("timeline"))
          CURSOR -> refused(400, "bad_cursor", "bad cursor")
          else -> Raw(200, golden("timeline"))
        }
      })
    val chat = model(board)
    chat.load()
    chat.load()
    assertEquals(
      listOf(
        "GET /api/v1/timeline",
        "GET /api/v1/timeline?since=$CURSOR",
        "GET /api/v1/timeline"
      ),
      timelineReads(board)
    )
    assertEquals(3, chat.state.value.page.size)
  }

  @Test
  fun aTimelineDeltaByKeyKeepsAChangedEntryInPlace() = runBlocking {
    val chat = model(ChatBoard())
    chat.load()
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":3,"to":3,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:41:00Z",
            "supervisor",
            "2026-11-01T04:41:00Z",
            "All good!",
            no = 2,
            ref = "s1"
          ) +
          "]}"
      )
    )
    val state = chat.state.value
    assertEquals(3, state.page.size)
    assertEquals(
      "supervisor@2026-11-01T04:41:00Z",
      state.page[0].key
    )
    assertEquals("All good!", state.page[0].entry.text)
  }

  @Test
  fun aNewEntryGoesInByAtAndADropRemovesItsKey() = runBlocking {
    val chat = model(ChatBoard())
    chat.load()
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":3,"to":4,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:45:00Z",
            "supervisor",
            "2026-11-01T04:45:00Z",
            "Done.",
            no = 3,
            ref = "s1"
          ) +
          "]}"
      )
    )
    assertEquals(4, chat.state.value.page.size)
    assertEquals("Done.", chat.state.value.page[0].entry.text)
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":4,"to":4,"older":0,"live":true,"drop":["hand@2026-11-01T04:40:00Z"],"entries":[]}"""
      )
    )
    assertEquals(3, chat.state.value.page.size)
    assertTrue(chat.state.value.page.none { it.key == "hand@2026-11-01T04:40:00Z" })
  }

  @Test
  fun aSnapshotReplacesThePageAndItsRange() = runBlocking {
    val chat = model(ChatBoard())
    chat.load()
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":true,"from":0,"to":10,"older":9,"live":false,"note":"No supervisor",""" +
          """"entries":[""" +
          entry("i9", "operator", "2026-11-01T05:00:00Z", "hello", input = 9) +
          "]}"
      )
    )
    val state = chat.state.value
    assertEquals(1, state.page.size)
    assertEquals("i9", state.page[0].key)
    assertEquals(10, state.to)
    assertEquals(9, state.before)
    assertFalse(state.live)
    assertEquals("No supervisor", state.note)
  }

  @Test
  fun aGapRepublishesTheHeldPageExactlyOnce() = runBlocking {
    val gate = CompletableDeferred<Unit>()
    val reads = AtomicInteger()
    val pageAt12 =
      timeline(
        10,
        entry(
          "supervisor@2026-11-01T05:00:00Z",
          "supervisor",
          "2026-11-01T05:00:00Z",
          "Fresh",
          no = 11,
          ref = "s1"
        ),
        entry(
          "operator@2026-11-01T04:59:00Z",
          "operator",
          "2026-11-01T04:59:00Z",
          "Hi",
          no = 10
        )
      )
    val board =
      ChatBoard(
        timelineAnswer = {
          if (reads.incrementAndGet() == 1) Raw(200, golden("timeline")) else Raw(200, pageAt12)
        },
        readGate = gate,
        gateAfter = 1
      )
    val bus = LiveBus(16)
    val chat = model(board, bus)
    chat.load()
    assertEquals(3, chat.state.value.to)
    val ready = CompletableDeferred<Unit>()
    val collector =
      launch(Dispatchers.Default) {
        bus.events.onSubscription { ready.complete(Unit) }.filter { it.fleet == FLEET }.collect {
          chat.reduce(it)
        }
      }
    ready.await()
    bus.publish(
      FLEET,
      "timeline",
      """{"snapshot":true,"from":0,"to":3,"older":0,"live":true,"entries":[]}"""
    )
    eventually("the snapshot is applied") { chat.state.value.to == 3 }
    bus.publish(
      FLEET,
      "timeline",
      """{"snapshot":false,"from":7,"to":9,"older":0,"live":true,"entries":[]}"""
    )
    eventually("the gap starts a read") { board.reads() == 2 }
    bus.publish(
      FLEET,
      "timeline",
      """{"snapshot":false,"from":11,"to":12,"older":0,"live":true,"entries":[]}"""
    )
    gate.complete(Unit)
    eventually("the page is read again") { chat.state.value.to == 12 }
    delay(100)
    assertEquals(2, board.reads())
    collector.cancelAndJoin()
  }

  @Test
  fun resyncReadsForEveryTimelineItNames() = runBlocking {
    val board =
      ChatBoard(timelineAnswer = { since ->
        if (since == null) Raw(200, golden("timeline")) else Raw(304, "")
      })
    val chat = model(board)
    chat.load()
    val start = board.reads()
    chat.reduce(LiveEvent(FLEET, "resync", """{"topics":["status"]}"""))
    assertEquals(start, board.reads())
    chat.reduce(LiveEvent(FLEET, "resync", """{"topics":["timeline"]}"""))
    assertEquals(start + 1, board.reads())
    chat.reduce(LiveEvent(FLEET, "resync", """{"topics":["status","timeline"]}"""))
    assertEquals(start + 2, board.reads())
    chat.reduce(LiveEvent(FLEET, "touched", """{"topics":["tasks"]}"""))
    assertEquals(start + 2, board.reads())
    chat.reduce(LiveEvent(FLEET, "touched", """{"topics":["timeline"]}"""))
    assertEquals(start + 3, board.reads())
  }

  @Test
  fun aHintOrADeltaDoesNotReadThePage() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    val start = timelineReads(board).size
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":3,"to":3,"older":0,"live":true,"entries":[]}"""
      )
    )
    assertEquals(start, timelineReads(board).size)
  }

  @Test
  fun anOlderPageKeepsTheAnchoredEntryAndTheCursor() = runBlocking {
    val latest =
      timeline(
        120,
        entry(
          "supervisor@2026-11-02T10:00:00Z",
          "supervisor",
          "2026-11-02T10:00:00Z",
          "Newest",
          no = 20,
          ref = "s1"
        ),
        entry(
          "operator@2026-11-02T09:00:00Z",
          "operator",
          "2026-11-02T09:00:00Z",
          "Earlier",
          no = 19
        )
      )
    val olderPage =
      timeline(
        70,
        entry(
          "supervisor@2026-11-01T10:00:00Z",
          "supervisor",
          "2026-11-01T10:00:00Z",
          "Old",
          no = 18,
          ref = "s1"
        ),
        entry(
          "operator@2026-11-01T09:00:00Z",
          "operator",
          "2026-11-01T09:00:00Z",
          "Older",
          no = 17
        )
      )
    val board =
      ChatBoard(timelineAnswer = { Raw(200, latest) }, olderAnswer = { Raw(200, olderPage) })
    val chat = model(board)
    chat.load()
    val anchor = chat.state.value.page[1].key
    val before =
      displayEntries(chat.state.value.page, chat.state.value.older)
        .indexOfFirst { it.key == anchor }
    chat.older()
    val state = chat.state.value
    assertEquals(2, state.older.size)
    assertEquals(70, state.before)
    assertEquals(
      before,
      displayEntries(state.page, state.older).indexOfFirst { it.key == anchor }
    )
    assertEquals("Older", displayEntries(state.page, state.older).last().entry.text)
    assertEquals(listOf("GET /api/v1/timeline?before=120"), board.calls.filter { "before=" in it })
  }

  @Test
  fun aFailedOlderPageKeepsTheListAndOffersRetry() = runBlocking {
    var fail = true
    val latest =
      timeline(
        120,
        entry("i2", "operator", "2026-11-02T09:00:00Z", "Earlier", input = 2)
      )
    val board =
      ChatBoard(
        timelineAnswer = { Raw(200, latest) },
        olderAnswer = {
          if (fail) refused(500, "internal", "boom")
          else Raw(200, timeline(70, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
        }
      )
    val chat = model(board)
    chat.load()
    chat.older()
    assertTrue(chat.state.value.olderFailed)
    assertEquals(1, chat.state.value.page.size)
    assertEquals(ChatBody.Content, chatBody(chat.state.value))
    fail = false
    chat.older()
    assertEquals(1, chat.state.value.older.size)
    assertFalse(chat.state.value.olderFailed)
    assertEquals(70, chat.state.value.before)
  }

  @Test
  fun loadingFailureAndARefusalAreTheScreensStates() = runBlocking {
    val board = ChatBoard(timelineAnswer = { throw BoardError.Unreachable })
    val chat = model(board)
    assertEquals(ChatBody.Loading, chatBody(chat.state.value))
    chat.load()
    assertEquals(ChatBody.Failed, chatBody(chat.state.value))
    assertTrue(chat.state.value.failed)

    val refusedBoard =
      ChatBoard(timelineAnswer = { refused(403, "forbidden", "Controls are off") })
    val refusedChat = model(refusedBoard)
    refusedChat.load()
    assertEquals(ChatBody.Refused, chatBody(refusedChat.state.value))
    assertEquals("Controls are off", refusedChat.state.value.refused)

    val unpaired = ChatBoard(timelineAnswer = { throw BoardError.Unpaired })
    val unpairedChat = model(unpaired)
    unpairedChat.load()
    assertTrue(unpairedChat.state.value.unpaired)
  }

  @Test
  fun anEmptyConversationSaysWhatTheBoardSays() = runBlocking {
    val board = ChatBoard(timelineAnswer = { Raw(200, timeline(0)) })
    val chat = model(board)
    chat.load()
    assertEquals("", chat.state.value.note)
    val noted = ChatBoard(timelineAnswer = { Raw(200, envelope("""{"live":true,"older":0,"note":"No supervisor","entries":[]}""")) })
    val notedChat = model(noted)
    notedChat.load()
    assertEquals("No supervisor", notedChat.state.value.note)
    assertEquals(ChatBody.Content, chatBody(notedChat.state.value))
  }

  @Test
  fun theLatestCountClearsWhenTheBottomIsReached() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    chat.scrolled(true)
    assertTrue(chat.state.value.aboveBottom)
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":3,"to":4,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:45:00Z",
            "supervisor",
            "2026-11-01T04:45:00Z",
            "One",
            no = 3,
            ref = "s1"
          ) +
          "]}"
      )
    )
    assertEquals(1, chat.state.value.newReplies)
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":4,"to":5,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:46:00Z",
            "supervisor",
            "2026-11-01T04:46:00Z",
            "Two",
            no = 4,
            ref = "s1"
          ) +
          "]}"
      )
    )
    assertEquals(2, chat.state.value.newReplies)
    chat.scrolled(false)
    assertFalse(chat.state.value.aboveBottom)
    assertEquals(0, chat.state.value.newReplies)
  }

  @Test
  fun theLatestThresholdIsFortyEightPixelsAboveTheBottom() {
    val threshold = 144
    assertFalse(aboveBottom(0, 0, threshold))
    assertFalse(aboveBottom(0, 144, threshold))
    assertTrue(aboveBottom(0, 145, threshold))
    assertTrue(aboveBottom(1, 0, threshold))
    assertEquals(0, latestCount(2, false, listOf(TimelineEntry(role = "supervisor"))))
    assertEquals(3, latestCount(2, true, listOf(TimelineEntry(role = "supervisor"))))
    assertEquals(
      3,
      latestCount(
        2,
        true,
        listOf(TimelineEntry(role = "supervisor"), TimelineEntry(role = "operator"))
      )
    )
  }

  @Test
  fun thePageStaysPinnedWithinFortyEightPixelsOfTheBottom() {
    val threshold = 144
    assertTrue(pinned(0, 0, threshold))
    assertTrue(pinned(0, 144, threshold))
    assertFalse(pinned(0, 145, threshold))
    assertFalse(pinned(1, 0, threshold))
  }

  @Test
  fun theOlderCountIsTheCursorOfTheOlderPage() = runBlocking {
    val board =
      ChatBoard(
        timelineAnswer = {
          Raw(
            200,
            timeline(
              7,
              entry("i9", "operator", "2026-11-02T10:00:00Z", "newest", input = 9)
            )
          )
        },
        olderAnswer = { Raw(200, timeline(0)) }
      )
    val chat = model(board)
    chat.load()
    assertEquals(7, chat.state.value.before)
    assertEquals(8, chat.state.value.to)
    chat.older()
    assertEquals(listOf("GET /api/v1/timeline?before=7"), board.calls.filter { "before=" in it })
  }

  @Test
  fun aDeltaBelowTheHeldCountUpdatesACoveredEntry() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    val reads = board.reads()
    val key = "operator@2026-11-01T04:40:00Z"
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":2,"to":2,"older":0,"live":true,"entries":[""" +
          entry(
            key,
            "operator",
            "2026-11-01T04:40:00Z",
            "status?",
            no = 1,
            delivery = "delivered",
            delivered = "2026-11-01T04:41:00Z"
          ) +
          "]}"
      )
    )
    val state = chat.state.value
    assertEquals(3, state.to)
    assertEquals(reads, board.reads())
    assertEquals("delivered", state.page.first { it.key == key }.entry.delivery)
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":2,"to":2,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:50:00Z",
            "supervisor",
            "2026-11-01T04:50:00Z",
            "New",
            no = 3,
            ref = "s1"
          ) +
          "]}"
      )
    )
    assertEquals(3, chat.state.value.page.size)
  }

  @Test
  fun aDeltaWithoutAHeldPageReadsThePage() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    assertEquals(0, board.reads())
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":0,"to":1,"older":0,"live":true,"entries":[""" +
          entry(
            "supervisor@2026-11-01T04:41:00Z",
            "supervisor",
            "2026-11-01T04:41:00Z",
            "Hi",
            no = 1,
            ref = "s1"
          ) +
          "]}"
      )
    )
    assertEquals(1, board.reads())
    assertEquals(3, chat.state.value.page.size)
    assertEquals(3, chat.state.value.to)
  }

  @Test
  fun aFullReadCountsTheSupervisorRepliesItAdds() = runBlocking {
    val added =
      timeline(
        0,
        entry(
          "supervisor@2026-11-01T04:50:00Z",
          "supervisor",
          "2026-11-01T04:50:00Z",
          "Newest",
          no = 3,
          ref = "s1"
        ),
        entry(
          "supervisor@2026-11-01T04:41:00Z",
          "supervisor",
          "2026-11-01T04:41:00Z",
          "All good.",
          no = 2,
          ref = "s1"
        ),
        entry(
          "hand@2026-11-01T04:40:00Z",
          "hand",
          "2026-11-01T04:40:00Z",
          "s1 started · claude sonnet low",
          ref = "s1"
        ),
        entry(
          "operator@2026-11-01T04:40:00Z",
          "operator",
          "2026-11-01T04:40:00Z",
          "status?",
          no = 1
        )
      )
    val board =
      ChatBoard(timelineAnswer = { since ->
        if (since == null) Raw(200, golden("timeline")) else Raw(200, added)
      })
    val chat = model(board)
    chat.load()
    chat.scrolled(true)
    chat.load()
    assertEquals(1, chat.state.value.newReplies)
    chat.load()
    assertEquals(1, chat.state.value.newReplies)
  }

  @Test
  fun aDayDividerAppearsOnlyWhereTheDayChanges() {
    val rows =
      chatRows(
        pageKeys(
          listOf(
            TimelineEntry(role = "supervisor", at = "2026-11-02T10:00:00Z", text = "Two"),
            TimelineEntry(role = "operator", at = "2026-11-02T09:00:00Z", text = "One"),
            TimelineEntry(role = "supervisor", at = "2026-11-01T23:00:00Z", text = "Old")
          )
        ),
        UTC
      )
    val days = rows.filterIsInstance<ChatRow.Day>()
    assertEquals(1, days.size)
    assertEquals("Mon 2 Nov", days.single().label)
    assertEquals(2, rows.indexOf(days.single()))
    assertEquals(
      0,
      chatRows(
        pageKeys(
          listOf(
            TimelineEntry(role = "supervisor", at = "2026-11-02T10:00:00Z", text = "Two"),
            TimelineEntry(role = "operator", at = "2026-11-02T09:00:00Z", text = "One")
          )
        ),
        UTC
      ).count { it is ChatRow.Day }
    )
  }

  @Test
  fun consecutiveWakesAreOneLineThatExpandsToTheirOwnLines() {
    val wakes =
      listOf(
        TimelineEntry(role = "hand", at = "2026-11-01T12:28:00Z", text = "wake: decision.answered d11"),
        TimelineEntry(role = "hand", at = "2026-11-01T12:28:00Z", text = "wake: report.done r8"),
        TimelineEntry(role = "hand", at = "2026-11-01T12:29:00Z", text = "wake: attempt.reported a1: r1 done")
      )
    val folded = TimelineEntry(role = "wakes", at = "2026-11-01T12:29:00Z", wakes = wakes)
    val rows = chatRows(pageKeys(listOf(folded)), UTC)
    val line = rows.single() as ChatRow.Wakes
    assertEquals(3, line.entry.entry.wakes.size)
    assertEquals("3 wakes 12:28–12:29", wakesWords(line.entry.entry.wakes, UTC))
    assertEquals(
      listOf("decision answered d11", "report done r8", "attempt reported a1: r1 done"),
      line.entry.entry.wakes.map { handWords(it.text) }
    )
  }

  @Test
  fun aRepeatedRoleAndAtTakesTheLowerSuffixFromTheOldestEntry() {
    val page =
      pageKeys(
        listOf(
          TimelineEntry(role = "hand", at = "2026-11-01T10:00:00Z", text = "c"),
          TimelineEntry(role = "hand", at = "2026-11-01T10:00:00Z", text = "b"),
          TimelineEntry(role = "hand", at = "2026-11-01T10:00:00Z", text = "a")
        )
      )
    assertEquals(
      listOf("hand@2026-11-01T10:00:00Z#3", "hand@2026-11-01T10:00:00Z#2", "hand@2026-11-01T10:00:00Z"),
      page.map { it.key }
    )
  }

  @Test
  fun theWorkingLineSaysHowLongAndWhereItIs() {
    val now = epoch("2026-11-01T04:44:00Z")!!
    val working =
      TimelineWorking(
        ref = "s1",
        since = "2026-11-01T04:40:00Z",
        on = "on a wake",
        last = "2026-11-01T04:43:48Z",
        from = "2026-11-01T04:19:00Z",
        input = 3
      )
    assertEquals(
      "s1 working · 4m · last output 12s ago · on your 04:19 message",
      workingWords(working, now, UTC)
    )
    assertEquals(
      "s1 working · 4m · last output 12s ago · since the turn began",
      workingWords(working.copy(on = "since the turn began", input = 0, from = ""), now, UTC)
    )
    assertEquals("2h 5m", elapsedWords(now - 125 * 60_000, now))
  }

  @Test
  fun theWorkingTimersTickWithoutTheEventStream() = runBlocking {
    var clock = 1_760_000_000_000L
    val working =
      """{"live":true,"older":0,"working":{"ref":"s1","since":"2026-11-01T04:40:00Z","on":"since the turn began","last":"2026-11-01T04:41:00Z"},"entries":[]}"""
    val board =
      ChatBoard(features = emptyList(), timelineAnswer = { Raw(200, envelope(working)) })
    val chat = ChatModel(FLEET, board, ComposingDrafts(), LiveBus(8), 60_000, { clock })
    val job = launch(Dispatchers.Default) { chat.run() }
    eventually("the working line is read") { chat.state.value.working != null }
    clock += 5_000
    eventually("the timer moved") { chat.state.value.now == clock }
    job.cancelAndJoin()
  }

  @Test
  fun theHandLinesWordsDropTheWakePrefixAndTheEventDots() {
    assertEquals("decision answered d11", handWords("wake: decision.answered d11"))
    assertEquals("attempt failed a5", handWords("wake: attempt.failed a5:"))
    assertEquals("s1 started · claude sonnet low", handWords("s1 started · claude sonnet low"))
  }

  @Test
  fun aDroppedCursorFallsBackToAPlainRead() = runBlocking {
    val board =
      ChatBoard(timelineAnswer = { since ->
        when (since) {
          null -> Raw(200, golden("timeline"))
          else -> Raw(400, """{"error":{"status":400,"code":"bad_cursor","message":"bad"}}""")
        }
      })
    val chat = model(board)
    chat.load()
    chat.load()
    assertEquals(3, board.reads())
    assertNull(chat.state.value.refused)
  }

  @Test
  fun aShareWhileAMessageIsSendingIsRefusedAndKeepsTheDraft() = runBlocking {
    val gate = CompletableDeferred<Unit>()
    val board =
      ChatBoard(
        messageAnswer = {
          kotlinx.coroutines.runBlocking { gate.await() }
          Raw(200, golden("message-sent"))
        }
      )
    val chat = model(board)
    chat.load()
    chat.edit("old message")
    val sending = launch(Dispatchers.Default) { chat.sendNow() }
    try {
      eventually("the message is in flight") { chat.state.value.sending }
      chat.receive("new text", emptyList())
      assertEquals("old message", chat.state.value.draft)
      assertEquals("A message is sending. Share again when it has gone.", chat.state.value.attachError)
    } finally {
      gate.complete(Unit)
    }
    sending.join()
    assertEquals("", chat.state.value.draft)
  }

  @Test
  fun theSendPostsTheTextOnceAndWaitsForTheAnswer() = runBlocking {
    val gate = CompletableDeferred<Unit>()
    val board =
      ChatBoard(
        messageAnswer = {
          kotlinx.coroutines.runBlocking { gate.await() }
          Raw(200, golden("message-sent"))
        }
      )
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    val said = "please look at the cookie rename"
    chat.edit(said)
    val sending = launch(Dispatchers.Default) { chat.sendNow() }
    try {
      eventually("the message is in flight") { chat.state.value.sending }
      eventually("the message is posted") { board.posts.isNotEmpty() }
      eventually("the draft is flushed before the post") { drafts.text() == said }
      assertEquals(said, chat.state.value.draft)
      assertEquals(3, chat.state.value.page.size)
      assertTrue(chat.state.value.page.none { it.entry.text == said })
      assertEquals("""{"text":"$said"}""", board.posts.single())
      val second = launch(Dispatchers.Default) { chat.sendNow() }
      second.join()
      assertEquals(1, board.posts.size)
      chat.edit("please look again")
    } finally {
      gate.complete(Unit)
    }
    sending.join()
    assertEquals("please look again", chat.state.value.draft)
    assertEquals("please look again", drafts.text())
    assertFalse(chat.state.value.sending)
    assertTrue(chat.state.value.page.any { it.key == "i1" })
  }

  @Test
  fun theSendAnswerReplacesTheConversationAndEmptiesTheBox() = runBlocking {
    val board = ChatBoard()
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("hello from the phone")
    chat.sendNow()
    val state = chat.state.value
    assertEquals("", state.draft)
    assertEquals("", state.draftNote)
    assertEquals("", drafts.text())
    assertFalse(state.sending)
    assertEquals("", state.sendError)
    assertEquals(4, state.page.size)
    val sent = state.page.first { it.key == "i1" }.entry
    assertTrue(sent.queued)
    assertEquals("queued", deliveryWords(sent, UTC))
  }

  @Test
  fun aFailedSendKeepsTheTextAndTheBoardsWords() = runBlocking {
    val words = "invalid: message is 17001 bytes; the most is 16384"
    val board = ChatBoard(messageAnswer = { refused(400, "bad_request", words) })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("too long")
    chat.sendNow()
    val state = chat.state.value
    assertEquals("too long", state.draft)
    assertEquals("too long", drafts.text())
    assertEquals(words, state.sendError)
    assertFalse(state.sending)
    assertEquals(3, state.page.size)

    val down = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val retried = model(down, drafts = ComposingDrafts())
    retried.load()
    retried.edit("did it arrive?")
    retried.sendNow()
    assertEquals("did it arrive?", retried.state.value.draft)
    assertEquals("Not sure the message was sent.", retried.state.value.sendError)
  }

  @Test
  fun anAnswerThatCannotBeReadStillEmptiesTheBox() = runBlocking {
    val board = ChatBoard(messageAnswer = { Raw(200, "not an envelope") })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    val reads = board.reads()
    chat.edit("sent but unreadable")
    chat.sendNow()
    assertEquals("", chat.state.value.draft)
    assertEquals("", drafts.text())
    assertEquals("", chat.state.value.sendError)
    assertFalse(chat.state.value.sending)
    assertTrue(board.reads() > reads)
  }

  @Test
  fun anAcceptedSendEmptiesTheBoxAndTheStoreAndReadsAgain() = runBlocking {
    val board = ChatBoard(messageAnswer = { Raw(200, envelope("""{"accepted":true}""")) })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    val reads = board.reads()
    chat.edit("sent, then accepted")
    chat.sendNow()
    assertEquals("", chat.state.value.draft)
    assertEquals("", drafts.text())
    assertEquals("", chat.state.value.draftNote)
    assertFalse(chat.state.value.sending)
    assertEquals(1, board.posts.size)
    assertEquals(reads + 1, board.reads())
  }

  @Test
  fun aQueuedMessageReadsQueuedUntilTheStreamSaysDelivered() = runBlocking {
    val board = ChatBoard(timelineAnswer = { Raw(200, golden("message-sent")) })
    val chat = model(board)
    chat.load()
    val queued = chat.state.value.page.first { it.key == "i1" }.entry
    assertTrue(queued.queued)
    assertEquals("queued", deliveryWords(queued, UTC))
    chat.reduce(
      LiveEvent(
        FLEET,
        "timeline",
        """{"snapshot":false,"from":4,"to":4,"older":0,"live":true,"entries":[${deliveredEntry()}]}"""
      )
    )
    val state = chat.state.value
    val delivered = state.page.first { it.key == "i1" }.entry
    assertFalse(delivered.queued)
    assertEquals("delivered 04:40", deliveryWords(delivered, UTC))
    assertEquals("hello from the desktop", delivered.text)
    assertEquals("2026-11-01T04:40:00Z", delivered.delivered)
    assertEquals(4, state.page.size)
    assertEquals("i1", state.page[0].key)
  }

  @Test
  fun aDeliveredTimelineReadsTheBoardsReceipt() = runBlocking {
    val board = ChatBoard(timelineAnswer = { Raw(200, golden("message-delivered")) })
    val chat = model(board)
    chat.load()
    val state = chat.state.value
    val delivered = state.page.first { it.key == "i1" }.entry
    assertEquals("operator", delivered.role)
    assertEquals("hello from the desktop", delivered.text)
    assertEquals(1L, delivered.input)
    assertEquals("delivered", delivered.delivery)
    assertEquals("2026-11-01T04:40:00Z", delivered.delivered)
    assertFalse(delivered.queued)
    assertEquals("delivered 04:40", deliveryWords(delivered, UTC))
    assertEquals(4, state.page.size)
  }

  @Test
  fun theDeliveryWordsAreTheBoards() {
    val sent =
      TimelineEntry(
        role = "operator",
        delivery = "delivered",
        delivered = "2026-11-01T07:19:00Z"
      )
    assertEquals("delivered 07:19", deliveryWords(sent, UTC))
    assertEquals("queued", deliveryWords(sent.copy(queued = true), UTC))
    assertEquals(
      "queued",
      deliveryWords(sent.copy(delivery = "queued", queued = false), UTC)
    )
    assertEquals("", deliveryWords(sent.copy(delivery = "", delivered = ""), UTC))
  }

  @Test
  fun aDraftIsWrittenAfterTheLastKeystroke() = runBlocking {
    val drafts = ComposingDrafts()
    val chat = model(ChatBoard(), drafts = drafts, draftMillis = 100)
    val job = launch(Dispatchers.Default) { chat.run() }
    eventually("the page is read") { !chat.state.value.loading }
    chat.edit("a")
    delay(40)
    chat.edit("ab")
    delay(40)
    assertEquals(0, drafts.writes)
    eventually("the draft is written once") { drafts.writes == 1 }
    assertEquals("ab", drafts.text())
    delay(150)
    assertEquals(1, drafts.writes)
    job.cancelAndJoin()
  }

  @OptIn(ExperimentalCoroutinesApi::class)
  @Test
  fun theDraftWriteLandsTheWindowAfterTheLastKeystroke() = runTest {
    val drafts = ComposingDrafts()
    val start = 1_760_000_000_000L
    val chat =
      ChatModel(
        FLEET,
        ChatBoard(),
        drafts,
        LiveBus(32),
        5_000,
        { start + testScheduler.currentTime },
        DRAFT_MILLIS,
        StandardTestDispatcher(testScheduler)
      )
    val job = launch { chat.run() }
    runCurrent()
    assertFalse(chat.state.value.loading)
    chat.edit("a")
    runCurrent()
    advanceTimeBy(40)
    chat.edit("ab")
    runCurrent()
    advanceTimeBy(DRAFT_MILLIS - 1)
    runCurrent()
    assertEquals("the window restarted on the second keystroke", 0, drafts.writes)
    advanceTimeBy(1)
    runCurrent()
    assertEquals(1, drafts.writes)
    assertEquals("ab", drafts.text())
    assertEquals(start + 40 + DRAFT_MILLIS, drafts.saved[FLEET]?.second)
    advanceTimeBy(DRAFT_MILLIS + 100)
    runCurrent()
    assertEquals(1, drafts.writes)
    job.cancelAndJoin()
  }

  @Test
  fun aStoredDraftIsRestoredOnlyIntoAnEmptyBox() = runBlocking {
    val drafts = ComposingDrafts(mapOf(FLEET to ("half a thought" to 1_760_000_000_000)))
    val chat = model(ChatBoard(), drafts = drafts)
    chat.restoreDraft()
    assertEquals("half a thought", chat.state.value.draft)
    assertEquals("Draft restored", chat.state.value.draftNote)
    val typed = model(ChatBoard(), drafts = drafts)
    typed.edit("mine")
    typed.restoreDraft()
    assertEquals("mine", typed.state.value.draft)
    assertEquals("", typed.state.value.draftNote)
  }

  @Test
  fun askingFromAPageBeforeChatOpenedKeepsTheStoredDraft() = runBlocking {
    val drafts = ComposingDrafts(mapOf(FLEET to ("half a thought" to 1_760_000_000_000)))
    val chat = model(ChatBoard(), drafts = drafts)
    chat.append(aboutLine("r90"))
    assertEquals("half a thought\nAbout r90: ", chat.state.value.draft)
    assertEquals(TextRange(chat.state.value.draft.length), chat.state.value.selection)
    val empty = model(ChatBoard())
    empty.append(aboutLine("t40"))
    assertEquals("About t40: ", empty.state.value.draft)
  }

  @Test
  fun askingWhileAMessageIsSendingLeavesOnlyTheNewLine() = runBlocking {
    val gate = CompletableDeferred<Unit>()
    val board =
      ChatBoard(
        messageAnswer = {
          kotlinx.coroutines.runBlocking { gate.await() }
          Raw(200, golden("message-sent"))
        }
      )
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("restart the worker")
    val sending = launch(Dispatchers.Default) { chat.sendNow() }
    try {
      eventually("the message is in flight") { chat.state.value.sending }
      chat.append(aboutLine("r90"))
    } finally {
      gate.complete(Unit)
    }
    sending.join()
    assertEquals("About r90: ", chat.state.value.draft)
    assertEquals("About r90: ", drafts.text())
    chat.sendNow()
    assertEquals("""{"text":"About r90: "}""", board.posts.last())
  }

  @Test
  fun askingOverAnUnsureDraftStillChecksTheTimelineBeforeItSends() = runBlocking {
    val drafts = ComposingDrafts(mapOf(FLEET to ("ok" to 1_760_000_000_000)))
    drafts.writeUnsure(FLEET, UnsureSend("ok", 0))
    val board =
      ChatBoard(
        timelineAnswer = {
          Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T04:40:00Z", "ok", input = 1)))
        }
      )
    val asking = model(board, drafts = drafts)
    asking.append(aboutLine("r90"))
    assertEquals(UNSURE_SENT, asking.state.value.sendError)
    asking.edit("ok\nAbout r90: why")
    asking.flushDraft()
    val fresh = model(board, drafts = drafts)
    fresh.restoreDraft()
    assertEquals(UNSURE_SENT, fresh.state.value.sendError)
    fresh.sendNow()
    assertEquals(emptyList<String?>(), board.posts.toList())
    assertEquals("About r90: why", fresh.state.value.draft)
    assertEquals("About r90: why", drafts.text())
    assertTrue(fresh.state.value.sendNote.startsWith("Already sent"))
    assertEquals(null, drafts.readUnsure(FLEET))
  }

  @Test
  fun askingOverAnUnsureSendOfFilesAloneDoesNotSendThemAgain() = runBlocking {
    val drafts = ComposingDrafts()
    drafts.writeFiles(FLEET, listOf(Attached("a.png")), 1_760_000_000_000)
    drafts.writeUnsure(FLEET, UnsureSend("", 0))
    val board =
      ChatBoard(
        timelineAnswer = {
          Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T04:40:00Z", "", input = 1)))
        }
      )
    val chat = model(board, drafts = drafts)
    chat.append(aboutLine("r90"))
    chat.sendNow()
    assertEquals(emptyList<String?>(), board.posts.toList())
    assertEquals("About r90: ", chat.state.value.draft)
    assertEquals(emptyList<Attached>(), chat.state.value.attached)
  }

  @Test
  fun emptyingTheBoxByHandDropsTheStoredDraft() = runBlocking {
    val drafts = ComposingDrafts()
    val chat = model(ChatBoard(), drafts = drafts, draftMillis = 50)
    val job = launch(Dispatchers.Default) { chat.run() }
    eventually("the page is read") { !chat.state.value.loading }
    chat.edit("gone")
    eventually("the draft is written") { drafts.text() == "gone" }
    chat.edit("")
    eventually("the stored draft is dropped") { drafts.text() == "" }
    job.cancelAndJoin()
  }

  @Test
  fun leavingTheScreenFlushesTheDraft() = runBlocking {
    val drafts = ComposingDrafts()
    val chat = model(ChatBoard(), drafts = drafts, draftMillis = 10_000)
    val job = launch(Dispatchers.Default) { chat.run() }
    eventually("the page is read") { !chat.state.value.loading }
    chat.edit("half written")
    job.cancelAndJoin()
    assertEquals("half written", drafts.text())
  }

  @Test
  fun aDraftOlderThanThirtyDaysIsDropped() {
    val day = 24L * 60 * 60 * 1000
    val all = mapOf(draftKey(FLEET, 1_000L) to "old")
    assertEquals("", liveDraft(all, FLEET, 1_000L + 30 * day, DRAFT_TTL_MILLIS))
    assertEquals("old", liveDraft(all, FLEET, 1_000L + 29 * day, DRAFT_TTL_MILLIS))
  }

  @Test
  fun theDraftFileKeepsOneTextPerFleet() {
    val other = "f000000000009"
    val all =
      mapOf(
        draftKey(FLEET, 5L) to "mine",
        draftKey(other, 5L) to "theirs",
        "$FLEET/d12" to "a decision note"
      )
    assertEquals(listOf(draftKey(FLEET, 5L)), fleetDraftKeys(all, FLEET))
    assertEquals("mine", liveDraft(all, FLEET, 6L, DRAFT_TTL_MILLIS))
    assertEquals("theirs", liveDraft(all, other, 6L, DRAFT_TTL_MILLIS))
    assertEquals("", liveDraft(all, "f00000000000f", 6L, DRAFT_TTL_MILLIS))
  }

  private suspend fun failing(failure: () -> Raw, text: String = "hello from the desktop"): Triple<ChatModel, ChatBoard, ComposingDrafts> {
    val board = ChatBoard(messageAnswer = { failure() })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit(text)
    chat.sendNow()
    return Triple(chat, board, drafts)
  }

  @Test
  fun eachErrorCodeSaysItsOwnWordsAndKeepsTheDraft() = runBlocking {
    val cases =
      listOf<Pair<() -> Raw, String>>(
        { refused(400, "bad_request", "invalid: message is empty") } to "invalid: message is empty",
        { refused(403, "forbidden", "controls are off on this board") } to "controls are off on this board",
        { refused(403, "forbidden", "") } to CONTROLS_OFF,
        { refused(500, "internal", "the supervisor path failed") } to "the supervisor path failed",
        { refused(500, "internal", "") } to "Could not send the message.",
        { throw BoardError.Busy } to "Your host is busy. Try again.",
        { throw BoardError.Unreachable } to "Your host is not reachable.",
        { throw BoardError.NoHost } to "Your host is not reachable.",
        { throw BoardError.BoardNotRunning } to "The Board is not running.",
        { throw BoardError.Lost } to UNSURE_SENT,
        { throw BoardError.TimedOut } to UNSURE_SENT
      )
    for ((failure, words) in cases) {
      val (chat, board, drafts) = failing(failure)
      assertEquals(words, chat.state.value.sendError)
      assertEquals("hello from the desktop", chat.state.value.draft)
      assertEquals("hello from the desktop", drafts.text())
      assertFalse(chat.state.value.sending)
      assertEquals(1, board.posts.size)
    }
  }

  @Test
  fun anUnpairedSendStopsTheFleetAndKeepsTheDraft() = runBlocking {
    val (chat, _, drafts) = failing({ throw BoardError.Unpaired })
    assertTrue(chat.state.value.unpaired)
    assertEquals("hello from the desktop", drafts.text())
    assertFalse(chat.state.value.sending)
  }

  @Test
  fun aLostSendThatTheTimelineShowsIsNotSentAgain() = runBlocking {
    val board =
      ChatBoard(messageAnswer = { throw BoardError.Lost })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    board.timelineAnswer = { Raw(200, golden("message-sent")) }
    chat.edit("hello from the desktop")
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("", chat.state.value.draft)
    assertEquals("", drafts.text())
    assertEquals("", chat.state.value.sendError)
    assertTrue(chat.state.value.page.any { it.key == "i1" })
  }

  @Test
  fun aRetryWaitsForTheEntryBeforeItSendsAgain() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    assertEquals(UNSURE_SENT, chat.state.value.sendError)
    assertEquals("hello from the desktop", chat.state.value.draft)
    board.timelineAnswer = { Raw(200, golden("message-sent")) }
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("", chat.state.value.draft)
    assertEquals("", drafts.text())
    assertEquals("", chat.state.value.sendError)
  }

  @Test
  fun aRetryReadsTheTimelineFirstAndSkipsTheRepeatWhenTheEntryIsThere() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    board.timelineAnswer = { Raw(200, golden("message-sent")) }
    val reads = timelineReads(board).size
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals(reads + 1, timelineReads(board).size)
    assertEquals("", chat.state.value.draft)
  }

  @Test
  fun aRestoredDraftAfterALostSendStillChecksTheTimelineFirst() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val drafts = ComposingDrafts()
    val first = model(board, drafts = drafts)
    first.load()
    first.edit("ok")
    first.sendNow()
    assertEquals(1, board.posts.size)
    board.timelineAnswer = {
      Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T04:40:00Z", "ok", input = 1)))
    }
    val fresh = model(board, drafts = drafts)
    fresh.restoreDraft()
    assertEquals("ok", fresh.state.value.draft)
    assertEquals(UNSURE_SENT, fresh.state.value.sendError)
    val reads = timelineReads(board).size
    fresh.sendNow()
    assertEquals(reads + 1, timelineReads(board).size)
    assertEquals(1, board.posts.size)
    assertEquals("", fresh.state.value.draft)
    assertEquals(null, drafts.readUnsure(FLEET))
  }

  @Test
  fun aRestoredDraftThatWasNeverLostSendsWithoutTheCheck() = runBlocking {
    val board = ChatBoard()
    val drafts = ComposingDrafts(mapOf(FLEET to ("ok" to 1_760_000_000_000)))
    val fresh = model(board, drafts = drafts)
    fresh.restoreDraft()
    assertEquals("", fresh.state.value.sendError)
    fresh.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals(0, timelineReads(board).size)
  }

  @Test
  fun anEditAwayFromTheHeldTextForgetsTheLostSend() = runBlocking {
    var answers = 0
    val board =
      ChatBoard(
        messageAnswer = {
          if (answers++ == 0) throw BoardError.Lost else Raw(200, golden("message-sent"))
        }
      )
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("first")
    chat.sendNow()
    assertEquals(UnsureSend("first", 0), drafts.readUnsure(FLEET))
    chat.edit("first, but longer")
    assertEquals(null, drafts.readUnsure(FLEET))
    chat.edit("first")
    val reads = timelineReads(board).size
    chat.sendNow()
    assertEquals(2, board.posts.size)
    assertEquals(reads, timelineReads(board).size)
  }

  @Test
  fun aLostSendIsKeptWithTheDraftAndClearedWithIt() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val drafts = ComposingDrafts()
    val chat = model(board, drafts = drafts)
    chat.load()
    chat.edit("ok")
    chat.sendNow()
    assertEquals(UnsureSend("ok", 0), drafts.readUnsure(FLEET))
    board.timelineAnswer = { Raw(200, golden("message-sent")) }
    chat.edit("hello from the desktop")
    chat.sendNow()
    assertEquals(null, drafts.readUnsure(FLEET))
    assertEquals("", drafts.text())
  }

  @Test
  fun theLostSendRoundTripsThroughItsStoredForm() {
    val sent = UnsureSend("line one\n\nline two  ", 42)
    assertEquals(sent, decodeUnsure(encodeUnsure(sent)))
    assertEquals(null, decodeUnsure("not a number\nhi"))
  }

  @Test
  fun aRetryThatFindsTheEntryTellsTheOperatorItWasAlreadySent() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val chat = model(board)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    board.timelineAnswer = { Raw(200, golden("message-sent")) }
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("", chat.state.value.draft)
    assertEquals("", chat.state.value.sendError)
    assertEquals("Already sent, queued", chat.state.value.sendNote)
    chat.edit("next")
    assertEquals("", chat.state.value.sendNote)
  }

  @Test
  fun anEmptyWriteRemovesTheDraftAndItsLostSendKey() {
    val other = "f000000000009"
    val prefs =
      MemoryPrefs(
        mapOf(
          draftKey(FLEET, 5L) to "ok",
          unsureKey(FLEET) to encodeUnsure(UnsureSend("ok", 3)),
          draftKey(other, 5L) to "theirs",
          unsureKey(other) to encodeUnsure(UnsureSend("theirs", 4))
        )
      )
    val drafts = PrefsComposerDrafts(prefs)
    drafts.write(FLEET, "", 9L)
    assertEquals(setOf(draftKey(other, 5L), unsureKey(other)), prefs.values.keys)
    assertNull(drafts.readUnsure(FLEET))
    assertEquals(UnsureSend("theirs", 4), drafts.readUnsure(other))
  }

  @Test
  fun aNonEmptyWriteKeepsTheLostSendKey() {
    val prefs = MemoryPrefs(mapOf(unsureKey(FLEET) to encodeUnsure(UnsureSend("ok", 3))))
    val drafts = PrefsComposerDrafts(prefs)
    drafts.write(FLEET, "ok", 9L)
    assertEquals(UnsureSend("ok", 3), drafts.readUnsure(FLEET))
    assertEquals(setOf(draftKey(FLEET, 9L), unsureKey(FLEET)), prefs.values.keys)
  }

  @Test
  fun anExpiredDraftTakesItsLostSendKeyWithIt() {
    val other = "f000000000009"
    val prefs =
      MemoryPrefs(
        mapOf(
          draftKey(FLEET, 1_000L) to "ok",
          unsureKey(FLEET) to encodeUnsure(UnsureSend("ok", 3)),
          draftKey(other, 1_000L) to "theirs",
          unsureKey(other) to encodeUnsure(UnsureSend("theirs", 4))
        )
      )
    val drafts = PrefsComposerDrafts(prefs, ttl = 100L)
    assertEquals("ok", drafts.read(FLEET, 1_099L))
    assertEquals(UnsureSend("ok", 3), drafts.readUnsure(FLEET))
    assertEquals("", drafts.read(FLEET, 1_100L))
    assertNull(drafts.readUnsure(FLEET))
    assertEquals(setOf(draftKey(other, 1_000L), unsureKey(other)), prefs.values.keys)
  }

  @Test
  fun aCorruptLostSendKeyIsNotTrusted() {
    assertNull(decodeUnsure("123"))
    assertNull(decodeUnsure(""))
    val prefs = MemoryPrefs(mapOf(unsureKey(FLEET) to "123"))
    assertNull(PrefsComposerDrafts(prefs).readUnsure(FLEET))
  }

  @Test
  fun aSendNoteIsNotSetBesideADraftTypedDuringTheRetryRead() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val chat = model(board)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    board.timelineAnswer = {
      chat.edit("typed during the read")
      Raw(200, golden("message-sent"))
    }
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("typed during the read", chat.state.value.draft)
    assertEquals("", chat.state.value.sendNote)
    assertEquals("", chat.state.value.sendError)
  }

  @Test
  fun aRetryThatFindsADeliveredEntryNamesItsDelivery() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val chat = model(board)
    chat.load()
    chat.edit("ok")
    chat.sendNow()
    board.timelineAnswer = {
      Raw(
        200,
        timeline(
          0,
          entry("i1", "operator", "2026-11-01T04:40:00Z", "ok", input = 1, delivery = "delivered")
        )
      )
    }
    chat.sendNow()
    assertEquals("Already sent, delivered", chat.state.value.sendNote)
  }

  @Test
  fun aSendThatPostsLeavesNoAlreadySentNote() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    chat.edit("ok")
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("", chat.state.value.sendNote)
  }

  @Test
  fun aNewerOperatorEntryWithOtherTextIsNotTheRetriedMessage() = runBlocking {
    val board =
      ChatBoard(
        timelineAnswer = {
          Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T04:40:00Z", "earlier", input = 1)))
        },
        messageAnswer = { throw BoardError.Lost }
      )
    val chat = model(board)
    chat.load()
    chat.edit("ok")
    chat.sendNow()
    board.timelineAnswer = {
      Raw(
        200,
        timeline(
          0,
          entry("i2", "operator", "2026-11-01T04:41:00Z", "something else", input = 2),
          entry("i1", "operator", "2026-11-01T04:40:00Z", "earlier", input = 1)
        )
      )
    }
    chat.sendNow()
    assertEquals(2, board.posts.size)
    assertEquals("", chat.state.value.sendNote)
  }

  @Test
  fun aNewerEntryWithCrlfAndTrailingSpaceIsTheRetriedMessage() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val chat = model(board)
    chat.load()
    chat.edit("line one\nline two")
    chat.sendNow()
    board.timelineAnswer = {
      Raw(
        200,
        timeline(
          0,
          entry("i1", "operator", "2026-11-01T04:40:00Z", "line one\\r\\nline two  \\n", input = 1)
        )
      )
    }
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals("", chat.state.value.draft)
    assertEquals("", chat.state.value.sendError)
  }

  @Test
  fun anIdenticalEntryOlderThanTheSendIsNotTheRetriedMessage() = runBlocking {
    val old = entry("i3", "operator", "2026-11-01T04:30:00Z", "ok", input = 3, delivery = "delivered")
    val board =
      ChatBoard(
        timelineAnswer = { Raw(200, timeline(0, old)) },
        messageAnswer = { throw BoardError.Lost }
      )
    val chat = model(board)
    chat.load()
    chat.edit("ok")
    chat.sendNow()
    chat.sendNow()
    assertEquals(2, board.posts.size)
    assertEquals("", chat.state.value.sendNote)
  }

  @Test
  fun aRetryThatCannotReadTheTimelineDoesNotSend() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.TimedOut })
    val chat = model(board)
    chat.load()
    chat.edit("did it arrive?")
    chat.sendNow()
    board.timelineAnswer = { throw BoardError.Unreachable }
    chat.sendNow()
    assertEquals(1, board.posts.size)
    assertEquals(UNSURE_SENT, chat.state.value.sendError)
    assertEquals("did it arrive?", chat.state.value.draft)
    assertFalse(chat.state.value.sending)
  }

  @Test
  fun aRetryWithNoEntryOnTheTimelineSendsOnceMore() = runBlocking {
    var answers = 0
    val board =
      ChatBoard(
        messageAnswer = {
          if (answers++ == 0) throw BoardError.Lost else Raw(200, golden("message-sent"))
        }
      )
    val chat = model(board)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    chat.sendNow()
    assertEquals(2, board.posts.size)
    assertEquals("", chat.state.value.draft)
    assertEquals("", chat.state.value.sendError)
  }

  @Test
  fun anEditedTextAfterALostSendIsPostedWithoutTheCheck() = runBlocking {
    val board = ChatBoard(messageAnswer = { throw BoardError.Lost })
    val chat = model(board)
    chat.load()
    chat.edit("first")
    chat.sendNow()
    val reads = timelineReads(board).size
    chat.edit("second")
    chat.sendNow()
    assertEquals(listOf("""{"text":"first"}""", """{"text":"second"}"""), board.posts.toList())
    assertEquals(reads + 1, timelineReads(board).size)
  }

  @Test
  fun anEntryAlreadyOnThePageIsNotTakenForTheRetriedMessage() = runBlocking {
    val board =
      ChatBoard(
        timelineAnswer = { Raw(200, golden("message-sent")) },
        messageAnswer = { throw BoardError.Lost }
      )
    val chat = model(board)
    chat.load()
    chat.edit("hello from the desktop")
    chat.sendNow()
    assertEquals(UNSURE_SENT, chat.state.value.sendError)
    assertEquals("hello from the desktop", chat.state.value.draft)
    assertEquals(1, board.posts.size)
  }

  @Test
  fun theQueuedAndAnsweredGoldenReadsQueuedThenDelivered() = runBlocking {
    val board = ChatBoard(timelineAnswer = { Raw(200, golden("message-states")) })
    val chat = model(board)
    chat.load()
    val operator = chat.state.value.page.map { it.entry }.filter { it.role == "operator" }
    assertEquals(
      listOf("queued", "delivered 04:40", ""),
      operator.map { deliveryWords(it, UTC) }
    )
    assertEquals(listOf(2L, 1L, 0L), operator.map { it.input })
  }

  @Test
  fun theKeyboardInsetIsAPureFunctionOfTheInsets() {
    assertFalse(keyboardShown(imeBottom = 0, navBottom = 48))
    assertFalse(keyboardShown(imeBottom = 48, navBottom = 48))
    assertTrue(keyboardShown(imeBottom = 800, navBottom = 48))
    assertTrue(tabsVisible(Tab.Chat, keyboard = false))
    assertFalse(tabsVisible(Tab.Chat, keyboard = true))
    assertTrue(tabsVisible(null, keyboard = true))
    assertTrue(tabsVisible(Tab.Tasks, keyboard = true))
    assertTrue(tabsVisible(Tab.Needs, keyboard = true))
    assertEquals(320, composerMaxDp(screenDp = 800, imeDp = 0))
    assertEquals(112, composerMaxDp(screenDp = 800, imeDp = 520))
    assertEquals(44, composerMaxDp(screenDp = 600, imeDp = 560))
  }

  private fun revealBoard(older: String) =
    ChatBoard(
      timelineAnswer = {
        Raw(200, timeline(120, entry("i5", "operator", "2026-11-05T09:00:00Z", "Latest", input = 5)))
      },
      olderAnswer = { Raw(200, older) }
    )

  @Test
  fun revealPagesOlderUntilTheOperatorMessageIsFound() = runBlocking {
    val board =
      revealBoard(timeline(0, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
    val chat = model(board)
    chat.load()
    chat.revealNow("i1", "")
    val held = chat.state.value
    val found = displayEntries(held.page, held.older).first { it.entry.input == 1L }
    assertEquals(found.key, held.focus)
    assertFalse(held.revealMissing)
    assertEquals(listOf("GET /api/v1/timeline?before=120"), board.calls.filter { "before=" in it })
  }

  @Test
  fun revealFindsAReplyByItsTimestamp() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val board = revealBoard(timeline(0, entry("s1", "supervisor", at, "Reply", no = 3)))
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at)
    val held = chat.state.value
    assertEquals("Reply", displayEntries(held.page, held.older).first { it.key == held.focus }.entry.text)
  }

  @Test
  fun revealIgnoresARepliesAtAnotherTimestampEvenWithTheSameText() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val board =
      revealBoard(
        timeline(
          0,
          entry("s2", "supervisor", "2026-11-01T09:30:00Z", "Same words", no = 4),
          entry("s1", "supervisor", at, "Same words", no = 3)
        )
      )
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at, "Same words")
    val held = chat.state.value
    assertEquals(at, displayEntries(held.page, held.older).first { it.key == held.focus }.entry.at)
  }

  @Test
  fun revealStopsAtTheEndOfTheConversationAndSaysSo() = runBlocking {
    val board = revealBoard(timeline(0, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
    val chat = model(board)
    chat.load()
    chat.revealNow("i99", "")
    assertNull(chat.state.value.focus)
    assertTrue(chat.state.value.revealMissing)
    assertEquals(1, board.calls.count { "before=" in it })
  }

  @Test
  fun revealStopsWhenAnOlderPageFailsAndDoesNotSayTheEntryIsGone() = runBlocking {
    val board = revealBoard(timeline(0, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
    board.olderAnswer = { refused(500, "internal", "boom") }
    val chat = model(board)
    chat.load()
    chat.revealNow("i1", "")
    assertTrue(chat.state.value.revealFailed)
    assertFalse(chat.state.value.revealMissing)
    assertNull(chat.state.value.focus)
    board.olderAnswer = {
      Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
    }
    chat.revealNow("i1", "")
    assertFalse(chat.state.value.revealFailed)
    assertFalse(chat.state.value.revealMissing)
    assertNotNull(chat.state.value.focus)
  }

  @Test
  fun revealPicksTheReplyWhoseTextAgreesWhenTwoShareATimestamp() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val board =
      revealBoard(
        timeline(
          0,
          entry("s2", "supervisor", at, "Second reply about the kiln schedule", no = 4),
          entry("s1", "supervisor", at, "First reply about the amber profile", no = 3)
        )
      )
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at, "First reply about the amber profile, in full and longer than held")
    val held = chat.state.value
    assertEquals(
      "First reply about the amber profile",
      displayEntries(held.page, held.older).first { it.key == held.focus }.entry.text
    )
    chat.revealNow("y10", at, "Second reply about the kiln schedule")
    val again = chat.state.value
    assertEquals(
      "Second reply about the kiln schedule",
      displayEntries(again.page, again.older).first { it.key == again.focus }.entry.text
    )
    chat.revealNow("y10", at, "Second reply about the kiln schedule")
    assertNotSame(again.jump, chat.state.value.jump)
  }

  @Test
  fun revealWithTwoRepliesAtOneTimestampAndNoAgreeingTextFindsNothing() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val board =
      revealBoard(
        timeline(
          0,
          entry("s2", "supervisor", at, "Alpha", no = 4),
          entry("s1", "supervisor", at, "Beta", no = 3)
        )
      )
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at, "Gamma")
    assertNull(chat.state.value.focus)
    assertTrue(chat.state.value.revealMissing)
  }

  @Test
  fun revealPicksTheReplyWhoseFirstSixtyFourCharactersAreEqual() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val shared = "The kiln profile was checked against the staging board: "
    val board =
      revealBoard(
        timeline(
          0,
          entry("s2", "supervisor", at, shared + "stale, and nothing else changed.", no = 4),
          entry("s1", "supervisor", at, shared + "fresh, and nothing else changed.", no = 3)
        )
      )
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at, shared + "fresh, and nothing else changed.")
    val held = chat.state.value
    assertEquals(
      shared + "fresh, and nothing else changed.",
      displayEntries(held.page, held.older).first { it.key == held.focus }.entry.text
    )
  }

  @Test
  fun revealOfAShortReplyIsNotTakenByALongerOneThatStartsWithIt() = runBlocking {
    val at = "2026-11-01T08:00:00Z"
    val board =
      revealBoard(
        timeline(
          0,
          entry("s2", "supervisor", at, "OK", no = 4),
          entry("s1", "supervisor", at, "OK, done", no = 3)
        )
      )
    val chat = model(board)
    chat.load()
    chat.revealNow("y9", at, "OK, done")
    var held = chat.state.value
    assertEquals("OK, done", displayEntries(held.page, held.older).first { it.key == held.focus }.entry.text)
    chat.revealNow("y10", at, "OK")
    held = chat.state.value
    assertEquals("OK", displayEntries(held.page, held.older).first { it.key == held.focus }.entry.text)
  }

  @Test
  fun retryRevealRunsTheLastRevealAgain() = runBlocking {
    onMain {
      val board = revealBoard("")
      board.olderAnswer = { refused(500, "internal", "boom") }
      val chat = model(board)
      chat.load()
      chat.reveal("i1", "", "")
      eventually("the failed older page") { chat.state.value.revealFailed }
      board.olderAnswer = {
        Raw(200, timeline(0, entry("i1", "operator", "2026-11-01T09:00:00Z", "Old", input = 1)))
      }
      chat.retryReveal()
      eventually("the entry after Retry") { chat.state.value.focus != null }
      assertFalse(chat.state.value.revealFailed)
    }
  }

  @Test
  fun revealStopsAfterTheCapOfPagesWithTheNotFoundWording() = runBlocking {
    var page = 0
    val board = revealBoard("")
    board.olderAnswer = {
      page++
      Raw(
        200,
        timeline(
          1000 - page,
          entry("o$page", "operator", "2026-10-01T09:00:00Z", "Old $page", input = 100L + page)
        )
      )
    }
    val chat = model(board)
    chat.load()
    chat.revealNow("i1", "")
    assertEquals(REVEAL_PAGES, board.calls.count { "before=" in it })
    assertTrue(chat.state.value.revealMissing)
    assertFalse(chat.state.value.revealFailed)
  }

  @Test
  fun returningToTheBottomClearsTheRevealedEntry() = runBlocking {
    val board = revealBoard(timeline(0))
    val chat = model(board)
    chat.load()
    chat.revealNow("i5", "")
    assertEquals(chat.state.value.page.first().key, chat.state.value.focus)
    chat.scrolled(true)
    chat.scrolled(false)
    assertNull(chat.state.value.focus)
  }

  @Test
  fun theHistoryFeatureShowsTheSearchOnlyOnBoardsThatHaveIt() = runBlocking {
    val withBoard = ChatBoard(features = listOf("events", "history"))
    val withoutBoard = ChatBoard(features = listOf("events"))
    val with = model(withBoard)
    val without = model(withoutBoard)
    val running = listOf(with, without).map { launch { it.run() } }
    eventually("the history flag") { with.state.value.history }
    eventually("the features read") { "GET /api/v1/meta" in withoutBoard.calls }
    assertFalse(without.state.value.history)
    running.forEach { it.cancelAndJoin() }
  }

  @Test
  fun aDraftLeftByLeavingTheScreenSurvivesAFreshProcessThroughThePhonesStore() = runBlocking {
    val prefs = MemoryPrefs()
    val chat = model(ChatBoard(), drafts = PrefsComposerDrafts(prefs), draftMillis = 10_000)
    val job = launch(Dispatchers.Default) { chat.run() }
    eventually("the page is read") { !chat.state.value.loading }
    chat.edit("half written")
    job.cancelAndJoin()
    assertEquals(setOf(draftKey(FLEET, 1_760_000_000_000)), prefs.values.keys)
    val reborn = model(ChatBoard(), drafts = PrefsComposerDrafts(prefs))
    reborn.restoreDraft()
    assertEquals("half written", reborn.state.value.draft)
    assertEquals("Draft restored", reborn.state.value.draftNote)
  }

  @Test
  fun aSentDraftIsGoneFromThePhonesStoreAndNoFreshProcessRestoresIt() = runBlocking {
    val prefs = MemoryPrefs()
    val chat = model(ChatBoard(), drafts = PrefsComposerDrafts(prefs))
    chat.load()
    chat.edit("ship it")
    chat.flushDraft()
    assertEquals(setOf(draftKey(FLEET, 1_760_000_000_000)), prefs.values.keys)
    chat.sendNow()
    assertEquals("", chat.state.value.draft)
    assertTrue(prefs.values.keys.none { draftSavedAt(it, FLEET) != null })
    val reborn = model(ChatBoard(), drafts = PrefsComposerDrafts(prefs))
    reborn.restoreDraft()
    assertEquals("", reborn.state.value.draft)
    assertEquals("", reborn.state.value.draftNote)
  }

  private fun delta(from: Int, to: Int, snapshot: Boolean, vararg entries: String) =
    LiveEvent(
      FLEET,
      "timeline",
      """{"snapshot":$snapshot,"from":$from,"to":$to,"older":0,"live":true,"entries":[${entries.joinToString(",")}]}"""
    )

  private fun reply(at: String, no: Int) = entry("supervisor@$at", "supervisor", at, "reply $no", no = no, ref = "s1")

  @Test
  fun timelineDeltasApplyInOrderAndAReplayOfAnEarlierOneChangesNothing() = runBlocking {
    val chat = model(ChatBoard())
    chat.load()
    val first = delta(3, 4, false, reply("2026-11-01T04:45:00Z", 3))
    chat.reduce(first)
    chat.reduce(delta(4, 5, false, reply("2026-11-01T04:46:00Z", 4)))
    val held = chat.state.value.page
    assertEquals(5, chat.state.value.to)
    assertEquals(listOf("reply 4", "reply 3"), held.take(2).map { it.entry.text })
    chat.reduce(first)
    assertEquals(held, chat.state.value.page)
    assertEquals(5, chat.state.value.to)
  }

  @Test
  fun aSnapshotOlderThanThePageHeldAndAReusedRangeAreDropped() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    val held = chat.state.value.page
    val reads = timelineReads(board).size
    chat.reduce(delta(0, 2, true, entry("i9", "operator", "2026-11-01T05:00:00Z", "old", input = 9)))
    assertEquals(held, chat.state.value.page)
    assertEquals(3, chat.state.value.to)
    chat.reduce(delta(1, 3, false, reply("2026-11-01T04:50:00Z", 9)))
    assertEquals(held, chat.state.value.page)
    assertEquals(3, chat.state.value.to)
    assertEquals(reads, timelineReads(board).size)
  }

  @Test
  fun signingOutClearsEveryKeyOfThoseFleetsAndNoOtherFleetsOrNeighbour() {
    val other = FLEET + "9"
    val prefs =
      MemoryPrefs(
        mapOf(
          draftKey(FLEET, 1_760_000_000_000) to "text",
          unsureKey(FLEET) to encodeUnsure(UnsureSend("ok", 3)),
          filesKey(FLEET) to encodeFiles(emptyList(), 1_760_000_000_000),
          "$FLEET/d4" to "note",
          draftKey(other, 1_760_000_000_000) to "kept",
          "$other/d4" to "kept note"
        )
      )
    clearFleetDrafts(prefs, setOf(FLEET))
    assertEquals(setOf(draftKey(other, 1_760_000_000_000), "$other/d4"), prefs.values.keys)
    val reborn = PrefsComposerDrafts(prefs)
    assertEquals("", reborn.read(FLEET, 1_760_000_000_001))
    assertEquals(null, reborn.readUnsure(FLEET))
    assertEquals(emptyList<Attached>(), reborn.readFiles(FLEET, 1_760_000_000_001))
    assertEquals("", PrefsDrafts(prefs).read(FLEET, "d4"))
  }

  @Test
  fun aSnapshotBelowTheHeldCountNeverTouchesACoveredEntry() = runBlocking {
    val board = ChatBoard()
    val chat = model(board)
    chat.load()
    val key = "operator@2026-11-01T04:40:00Z"
    val held = chat.state.value.page
    val before = held.first { it.key == key }.entry.delivery
    chat.reduce(
      delta(
        0,
        2,
        true,
        entry(key, "operator", "2026-11-01T04:40:00Z", "status?", no = 1, delivery = "delivered", delivered = "2026-11-01T04:41:00Z")
      )
    )
    assertEquals(3, chat.state.value.to)
    assertEquals(before, chat.state.value.page.first { it.key == key }.entry.delivery)
    assertEquals(held, chat.state.value.page)
  }
}
