package io.github.atqamz.handcompanion

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.flow.updateAndGet
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

enum class Tab {
  Needs,
  Tasks,
  Chat
}

enum class Opens {
  Card,
  Choice,
  Row,
  Report,
  Unshown
}

data class Entry(val need: Need, val opens: Opens) {
  val key = "${need.kind}:${need.ref}"

  val expands = opens == Opens.Card || opens == Opens.Choice

  fun unshown() = "the ${need.word.lowercase()} item" + need.ref?.takeIf(String::isNotEmpty)?.let { " $it" }.orEmpty()
}

data class Notice(val ref: String, val text: String)

data class Drawn(val entry: String, val ref: String?, val keys: Keys?)

data class FleetState(
  val name: String? = null,
  val pill: Badge? = null,
  val waiting: Int = 0,
  val tone: Tone = Tone.Neutral,
  val working: Boolean = false,
  val agentState: String = "",
  val loaded: Boolean = false,
  val tab: Tab? = null,
  val entries: List<Entry> = emptyList(),
  val more: Int = 0,
  val open: String? = null,
  val marking: Set<String> = emptySet(),
  val cleared: String? = null,
  val summary: String? = null,
  val notice: Notice? = null,
  val warnings: Map<String, String> = emptyMap(),
  val unpaired: Boolean = false,
  val band: Band? = null,
  val reachable: Boolean = true,
  val hint: String = "",
  val hintBlocked: Boolean = false,
  val supervisor: Supervisor? = null,
  val limits: List<String> = emptyList(),
  val controlBusy: HeadControl? = null,
  val stopArmedUntil: Long? = null,
  val headNote: HeadNote? = null,
  val pressed: Map<String, String> = emptyMap(),
  val pressing: Set<String> = emptySet(),
  val deadline: Long? = null,
  val left: String? = null,
  val finished: String? = null,
  val tasks: TasksState = TasksState(),
  val machines: List<Machine> = emptyList()
)

private fun opens(need: Need) =
  when (need.kind) {
    "report" -> Opens.Report
    "blocked" -> Opens.Card
    "worker" -> if (need.keys != null) Opens.Card else Opens.Row
    "decision" -> Opens.Choice
    "failure", "quiet", "kept" -> Opens.Row
    "nosup", "stalled", "resume", "artifacts" -> Opens.Card
    "limited" -> if (need.attempt.isNullOrEmpty()) Opens.Card else Opens.Row
    else -> Opens.Unshown
  }

fun entriesOf(items: List<Need>) = items.map { Entry(it, opens(it)) }

private fun refusal(ref: String, error: BoardError) =
  when (error) {
    is BoardError.Conflict -> "$ref is already read."
    BoardError.Lost,
    BoardError.TimedOut -> "Not sure $ref was marked read."
    else -> "Could not mark $ref read."
  }

private fun pressRefusal(ref: String, error: BoardError) =
  when (error) {
    BoardError.Lost,
    BoardError.TimedOut -> "Not sure the key reached $ref."
    BoardError.Busy -> "Your host is busy. Try again."
    else -> "Could not press a key on $ref."
  }

data class TasksState(
  val loaded: Boolean = false,
  val all: Boolean = false,
  val groups: List<TaskGroup> = emptyList(),
  val hidden: Int = 0,
  val finished: Int = 0,
  val failed: Boolean = false
)

data class TaskLine(val task: TaskRow, val depth: Int, val under: String? = null)

fun lines(group: TaskGroup): List<TaskLine> {
  val seen = mutableSetOf<String>()
  return group.tasks.map { task ->
    val parent = task.parent.takeIf { it.isNotEmpty() && it != task.ref }
    val nested = parent != null && parent in seen
    seen += task.ref
    TaskLine(task, if (nested) 1 else 0, parent.takeIf { !nested })
  }
}

enum class TasksBody {
  Loading,
  Failed,
  Empty,
  Rows
}

fun tasksBody(tasks: TasksState) =
  when {
    tasks.failed && tasks.groups.isEmpty() -> TasksBody.Failed
    !tasks.loaded -> TasksBody.Loading
    tasks.groups.isEmpty() -> TasksBody.Empty
    else -> TasksBody.Rows
  }

fun tasksFooter(tasks: TasksState): String? =
  "Show all finished tasks (${tasks.finished})".takeIf { !tasks.all && tasks.finished > 0 }

fun tasksHidden(tasks: TasksState): String? =
  tasks.hidden.takeIf { it > 0 }?.let {
    "$it more ${if (it == 1) "task is" else "tasks are"} not shown"
  }

fun dueDay(due: String): String =
  epoch(due)?.let {
    SimpleDateFormat("MMM d", Locale.ENGLISH)
      .apply { timeZone = TimeZone.getTimeZone("UTC") }
      .format(Date(it))
  } ?: due

fun waitsLine(waits: TaskWaits): String {
  val due = "Waits until ${dueDay(waits.due)}"
  return if (waits.note.isEmpty()) due else "$due: ${waits.note}"
}

val Machine.away
  get() = state == "unreachable" || needsUpdate

fun machineLine(machine: Machine, now: Date = Date()): String {
  val heard =
    epoch(machine.lastSeen)?.let {
      val day = SimpleDateFormat("yyyyMMdd", Locale.ROOT)
      if (day.format(Date(it)) == day.format(now)) localTime(machine.lastSeen) else localDay(machine.lastSeen)
    }
  val line =
    when {
      machine.needsUpdate -> "needs update" + heard?.let { ", not heard since $it" }.orEmpty()
      machine.state == "unreachable" -> "unreachable" + heard?.let { " since $it" }.orEmpty()
      machine.state == "paired" -> "paired"
      machine.working == 0 -> "no worker"
      else -> "${machine.working} working"
    }
  val held = machine.openOrders.takeIf { machine.away && it > 0 } ?: return line
  return "$line · $held ${if (held == 1) "order" else "orders"} held"
}

fun machineOf(task: TaskRow): String =
  task.attempt?.takeIf { it.status == "running" || it.status == "launching" }?.machine.orEmpty()

fun rowState(task: TaskRow, machines: List<Machine>): String {
  val machine = machineOf(task)
  val away = task.state == "running" && machines.any { it.name == machine && it.state == "unreachable" }
  return if (away) "unreachable" else task.state
}

fun stateTone(state: String) =
  when (state) {
    "failing" -> Tone.Fail
    "waiting", "unreachable" -> Tone.Wait
    "running",
    "passing" -> Tone.Pass
    else -> Tone.Neutral
  }

enum class Body {
  Loading,
  Unpaired,
  Needs,
  Tasks,
  Chat
}

fun body(state: FleetState) =
  when {
    state.unpaired -> Body.Unpaired
    !state.loaded -> Body.Loading
    state.tab == Tab.Needs -> Body.Needs
    state.tab == Tab.Tasks -> Body.Tasks
    state.tab == Tab.Chat -> Body.Chat
    else -> Body.Loading
  }

private fun FleetState.expanding(): List<String> =
  entries.filter { it.expands }.map { it.key }

private const val LEFT = "left"

fun FleetState.openKey(): String? {
  val keys = expanding()
  return if (open == null) keys.firstOrNull() else open.takeIf { it in keys }
}

fun FleetState.drawn(entry: Entry): Drawn {
  val need = entry.need
  if (need.kind != "worker") return Drawn(entry.key, supervisor?.ref, supervisor?.keys)
  return Drawn(
    entry.key,
    need.attempt?.takeIf(String::isNotEmpty) ?: need.ref,
    need.keys?.let { Keys(it.revision, it.digest, it.pressed) }
  )
}

data class Triage(val at: Int, val of: Int) {
  val first = at == 1
  val last = at == of
}

fun FleetState.triage(): Triage? {
  val keys = expanding()
  val at = keys.indexOf(openKey())
  return if (at < 0) null else Triage(at + 1, keys.size)
}

data class Offer(val entry: Entry?, val count: Int)

fun Entry.page(): ThreadTarget =
  if (opens == Opens.Report) refTarget((need.report ?: need.ref).orEmpty())
  else refTarget(need.attempt.orEmpty())

private fun Entry.openable() =
  when (opens) {
    Opens.Card,
    Opens.Choice -> true
    Opens.Report -> page() is ThreadTarget.Report
    Opens.Row,
    Opens.Unshown -> page() is ThreadTarget.Attempt
  }

fun FleetState.offer(done: (Entry) -> Boolean): Offer? {
  val rest = entries.filterNot { done(it) || it.key in pressed }
  val count = waiting - (entries.size - rest.size)
  return if (count > 0) Offer(rest.firstOrNull { it.openable() }, count) else null
}

fun FleetState.needsOffer(): Offer? {
  val open = openKey()
  val done = open ?: finished ?: return null
  val offer = offer { it.key == done } ?: return null
  return if (open != null) offer.copy(entry = null) else offer
}

fun FleetState.deadline(): Long? {
  val entry = entries.firstOrNull { it.key == openKey() }
  return if (entry != null && entry.need.kind in SCREEN_KINDS) epoch(entry.need.denyAt) else null
}

fun remaining(deadline: Long, now: Long): String? {
  val left = deadline - now
  if (left <= 0) return null
  val seconds = (left + 999) / 1000
  return "${seconds / 60}:${(seconds % 60).toString().padStart(2, '0')}"
}

private fun FleetState.filled(status: Status, name: String): FleetState {
  val needs = status.needs
  val refs = needs.items.mapNotNull { it.report }.toSet()
  val next = copy(
    name = name,
    pill = pill(status),
    waiting = needs.waiting,
    tone = toneOf(needs.items.firstOrNull()?.tone),
    working = status.agentState == "working",
    loaded = true,
    tab = tab ?: Tab.Tasks,
    entries = entriesOf(needs.items),
    more = needs.more,
    marking = marking intersect refs,
    cleared = needs.cleared?.let(::localTime),
    summary = needs.summary,
    unpaired = false,
    band = null,
    hint = status.composerHint,
    hintBlocked = status.agentState == "blocked",
    supervisor = status.supervisor,
    limits = status.limits.map(::limitLine) + status.shares.filter(Share::held).map(::shareLine),
    agentState = status.agentState,
    machines = status.machines,
    reachable = true,
    stopArmedUntil = if (supervisor == status.supervisor) stopArmedUntil else null
  )
  val keys = next.expanding()
  val topMoved = keys.firstOrNull() != expanding().firstOrNull()
  val kept =
    when {
      tab != Tab.Needs -> open?.takeIf { it in keys || it == "" && !topMoved }
      entries.isEmpty() -> null
      else -> openKey()?.takeIf { it in keys } ?: if (open == "") "" else LEFT
    }
  val gone = openKey()?.takeIf { tab == Tab.Needs && kept == LEFT }
  val cleared = entries.isEmpty() || next.entries.isEmpty()
  return next.copy(open = kept, finished = if (cleared) null else gone ?: finished)
}

fun limitLine(limit: Limit): String {
  val reset = limit.until?.let(::localTime)?.let { "resets at $it" } ?: "reset unknown"
  return listOf("${accountLabel(limit.harness, limit.account)} is at its usage limit, $reset", limit.stopped.joinToString(" "))
    .filter(String::isNotEmpty)
    .joinToString(" · ")
}

fun shareLine(share: Share): String {
  val opens = share.opens?.let(::localDay)?.let { "opens at $it" } ?: "opening time unknown"
  val spare = if (share.spare.isEmpty()) "" else "new workers start on ${share.harness} (${share.spare})"
  return listOf("${share.harness} (${share.account}) is at your own share, $opens", spare, share.stopped.joinToString(" "))
    .filter(String::isNotEmpty)
    .joinToString(" · ")
}

internal val SCREEN_KINDS = setOf("blocked", "worker")

private const val NOTICE_MILLIS = 4_000L
internal const val OPEN_PAUSE_MILLIS = 500L
private const val SCREEN_MOVED = "The screen moved; nothing was sent."
private const val SUPERVISOR_CHANGED = "The supervisor changed; nothing was done."
private const val SCREEN_DENIED = "The screen was denied."
private const val LINK_SLOW_MILLIS = 5_000L
private const val LIVE_FAILURES = 3
private const val RESTART_LIMIT_MILLIS = 30_000L

private data class Receipt(val notice: Notice, val entry: String)

private fun FleetState.noticed(notice: Notice?): FleetState =
  copy(notice = notice, pressed = emptyMap())

class FleetModel(
  private val fleet: String,
  name: String?,
  transport: Transport,
  private val host: () -> String?,
  private val clock: () -> String = { hhmm(Date()) },
  private val noticeMillis: Long = NOTICE_MILLIS,
  private val nowMillis: () -> Long = { System.currentTimeMillis() },
  private val bus: LiveBus = LiveBus.shared,
  private val pollMillis: Long = POLL_MILLIS,
  private val startLive: (String) -> Unit = { Core.live(it) },
  private val stopLive: () -> Unit = { Core.unlive() },
  private val receiptMillis: Long = RECEIPT_MILLIS,
  private val errorMillis: Long = ERROR_MILLIS,
  private val warnMillis: Long = WARN_MILLIS,
  private val stopArmMillis: Long = STOP_ARM_MILLIS,
  private val slowMillis: Long = LINK_SLOW_MILLIS,
  private val tray: Tray = NoTray,
  private val elapsed: () -> Long = { System.nanoTime() / 1_000_000 }
) : ViewModel() {
  private val mutableState = MutableStateFlow(FleetState(name = name))
  val state: StateFlow<FleetState> = mutableState

  private val client = BoardClient(fleet, transport)
  private val lock = Mutex()
  private val tasksLock = Mutex()
  private var downSince: String? = null
  private var denied: Long? = null
  private var opened: String? = null
  private var openedAt = 0L
  private var landedAt: Long? = null
  private var handled = 0
  private var supported: Boolean? = null
  private var slow: Job? = null
  private var clockOffset: Long = 0
  internal val liveFailures = MutableStateFlow(0)
  private val noteTokens = AtomicLong(0)
  private val settling = Settling(fleet)

  suspend fun run() {
    refresh()
    while (!state.value.unpaired) {
      val events = eventsSupported()
      if (events == true) return live()
      if (state.value.unpaired) return
      bus.down(fleet)
      if (events == false) return poll()
      delay(pollMillis)
      refresh()
    }
  }

  suspend fun poll() {
    while (!state.value.unpaired) {
      refresh()
      delay(pollMillis)
    }
  }

  private suspend fun eventsSupported(): Boolean? {
    if (supported == true) return true
    val events =
      try {
        "events" in client.features()
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) {
          mutableState.update { it.copy(unpaired = true, band = null) }
        }
        return null
      }
    if (events) supported = true
    return events
  }

  private suspend fun live() {
    liveFailures.value = 0
    coroutineScope {
      val ended = CompletableDeferred<Unit>()
      var polling: Job? = null
      var restart: Job? = null
      var restartMillis = pollMillis
      var dropped = false
      fun fallBack() {
        if (polling?.isActive == true) return
        slow?.cancel()
        polling = launch {
          poll()
          ended.complete(Unit)
        }
      }
      val links = launch {
        bus.links.filter { it.fleet == fleet }.collect { link ->
          when (link.state) {
            "live" -> {
              slow?.cancel()
              val ending = polling
              ending?.cancel()
              restart?.cancel()
              restartMillis = pollMillis
              mutableState.update {
                if (it.band?.live == true) it.copy(band = null, reachable = true)
                else it.copy(reachable = true)
              }
              if (dropped) {
                dropped = false
                launch {
                  ending?.join()
                  reloadTasks()
                }
              }
            }
            "reconnecting" -> {
              dropped = true
              val count = liveFailures.updateAndGet { it + 1 }
              if (polling?.isActive == true) return@collect
              mutableState.update {
                it.copy(band = Band("Reconnecting…", retry = false, live = true))
              }
              slow?.cancel()
              slow = launch {
                delay(slowMillis)
                mutableState.update { state ->
                  if (state.band?.live != true) state
                  else
                    state.copy(
                      band =
                        Band(
                          "Can't reach ${host() ?: "your host"} since " +
                            hhmm(Date(link.since.coerceAtLeast(1))),
                          "Check that the host is on, that Hand's Board is running, " +
                            "and that this phone has internet.",
                          retry = false,
                          live = true
                        ),
                      reachable = false
                    )
                }
              }
              if (count >= LIVE_FAILURES) fallBack()
            }
            "unpaired" -> {
              mutableState.update { it.copy(unpaired = true, band = null) }
              ended.complete(Unit)
            }
            "stopped" -> {
              dropped = true
              fallBack()
              restart?.cancel()
              restart = launch {
                delay(restartMillis)
                restartMillis = (restartMillis * 2).coerceAtMost(RESTART_LIMIT_MILLIS)
                withContext(Dispatchers.IO) { startLive(fleet) }
              }
            }
          }
        }
      }
      val events = launch {
        bus.events.filter { it.fleet == fleet }.collect {
          if (it.topic == "status" || (it.topic == "resync" && "status" in topics(it.json))) {
            liveFailures.value = 0
          }
          reduce(it)
        }
      }
      try {
        withContext(Dispatchers.IO) { startLive(fleet) }
        ended.await()
      } finally {
        links.cancel()
        events.cancel()
        bus.down(fleet)
        polling?.cancel()
        restart?.cancel()
        slow?.cancel()
        slow = null
        withContext(NonCancellable + Dispatchers.IO) { stopLive() }
        bus.reset()
      }
    }
  }

  internal suspend fun reduce(event: LiveEvent) {
    when (event.topic) {
      "hello" -> {
        trackClock(event.json)
        val name =
          try {
            boardJson
              .parseToJsonElement(event.json)
              .jsonObject["fleet"]
              ?.jsonObject
              ?.get("name")
              ?.jsonPrimitive
              ?.content
          } catch (_: Exception) {
            null
          }
        if (name != null) mutableState.update { it.copy(name = name) }
      }
      "status" -> {
        trackClock(event.json)
        val status =
          try {
            boardJson.decodeFromString<Status>(event.json)
          } catch (_: Exception) {
            return
          }
        val known = state.value.name ?: fleet
        mutableState.update { it.filled(status, known) }
        arm()
        settle()
      }
      "touched" -> if ("tasks" in topics(event.json)) reloadTasks()
      "resync" -> {
        val moved = topics(event.json)
        if ("status" in moved) refresh()
        if ("tasks" in moved && "status" !in moved) reloadTasks()
      }
    }
  }

  private fun trackClock(json: String) {
    val now =
      try {
        boardJson.parseToJsonElement(json).jsonObject["now"]?.jsonPrimitive?.content
      } catch (_: Exception) {
        null
      }
    epoch(now)?.let { clockOffset = it - nowMillis() }
  }

  private fun boardNow() = nowMillis() + clockOffset

  private fun topics(json: String): List<String> =
    try {
      boardJson
        .parseToJsonElement(json)
        .jsonObject["topics"]
        ?.jsonArray
        ?.mapNotNull { it.jsonPrimitive.content }
        ?: emptyList()
    } catch (_: Exception) {
      emptyList()
    }

  private suspend fun reloadTasks() {
    if (mutableState.value.tab == Tab.Tasks && !tasksLock.isLocked) loadTasks()
  }

  fun retry() {
    if (!lock.isLocked && !tasksLock.isLocked) viewModelScope.launch { refresh() }
  }

  fun select(tab: Tab) {
    if (mutableState.value.tab != tab) opened = null
    mutableState.update {
      it.copy(
        tab = tab,
        open = it.open.takeIf { key -> key != LEFT || it.tab == tab },
        finished = it.finished.takeIf { _ -> it.tab == tab }
      )
    }
    arm()
  }

  fun arrive(tab: Tab) {
    select(tab)
    if (tab == Tab.Needs) viewModelScope.launch { openWorst() }
  }

  suspend fun openWorst() {
    mutableState.update { it.copy(open = LEFT, finished = null) }
    arm()
    val before = handled
    refresh()
    mutableState.update {
      if (it.open == LEFT && it.band == null && handled == before) it.copy(open = null) else it
    }
    arm()
  }

  fun openTasks() {
    if (mutableState.value.tasks.loaded || tasksLock.isLocked) return
    viewModelScope.launch { loadTasks() }
  }

  fun showAll() {
    if (tasksLock.isLocked) return
    viewModelScope.launch { loadTasks(all = true) }
  }

  suspend fun loadTasks(all: Boolean = mutableState.value.tasks.all) =
    tasksLock.withLock {
      try {
        val tasks = client.tasks(all).data
        mutableState.update {
          it.copy(
            unpaired = false,
            tasks =
              TasksState(
                loaded = true,
                all = tasks.all,
                groups = tasks.groups,
                hidden = tasks.hidden,
                finished = tasks.finishedCount
              )
          )
        }
      } catch (error: BoardError) {
        mutableState.update {
          it.copy(
            unpaired = it.unpaired || error == BoardError.Unpaired,
            band =
              if (it.tasks.groups.isNotEmpty()) Band("The Board's answer could not be read.")
              else it.band,
            tasks = it.tasks.copy(failed = true)
          )
        }
      }
    }

  private fun ready() =
    opened != null && opened == mutableState.value.openKey() && elapsed() - openedAt >= OPEN_PAUSE_MILLIS

  fun act(action: () -> Unit) {
    if (ready()) action()
  }

  fun onSupervisor(drawn: Drawn, action: () -> Unit) {
    val state = mutableState.value
    if (drawn.entry == state.openKey() && drawn.ref == state.supervisor?.ref) return action()
    val notice = Notice(drawn.ref.orEmpty(), SUPERVISOR_CHANGED)
    mutableState.update { it.noticed(notice) }
    viewModelScope.launch {
      refresh()
      expire(notice)
    }
  }

  fun appear() {
    opened = null
    arm()
  }

  fun toggle(key: String) {
    handled++
    mutableState.update { it.copy(open = if (it.openKey() == key) "" else key, finished = null) }
    arm()
  }

  fun openCard(key: String) {
    select(Tab.Needs)
    if (mutableState.value.openKey() == key) {
      handled++
      mutableState.update { it.copy(finished = null) }
    } else {
      toggle(key)
    }
    opened = null
    arm()
  }

  fun next(entry: Entry, pages: String): String {
    if (entry.expands) {
      openCard(entry.key)
      return ""
    }
    val target = entry.page()
    if (target == ThreadTarget.None) return pages
    land()
    return openPage(popTask(pages), target)
  }

  fun showRows() {
    select(Tab.Needs)
    handled++
    mutableState.update { it.copy(open = "", finished = null) }
    arm()
  }

  fun land() {
    landedAt = elapsed()
  }

  fun landed(action: () -> Unit) {
    if (landedAt?.let { elapsed() - it >= OPEN_PAUSE_MILLIS } != false) action()
  }

  fun step(by: Int) {
    handled++
    mutableState.update {
      val keys = it.expanding()
      val to = keys.indexOf(it.openKey()).takeIf { at -> at >= 0 }?.plus(by)
      if (to == null || to !in keys.indices) it else it.copy(open = keys[to], finished = null)
    }
    arm()
  }

  fun dismiss(notice: Notice) =
    mutableState.update { if (it.notice === notice) it.noticed(null) else it }

  fun warn(ref: String, text: String) =
    mutableState.update { it.copy(warnings = it.warnings + (ref to text)) }

  fun closeWarning(ref: String) =
    mutableState.update { it.copy(warnings = it.warnings - ref) }

  fun markRead(ref: String) {
    viewModelScope.launch { acknowledgeAndExpire(ref) }
  }

  suspend fun acknowledgeAndExpire(ref: String) {
    acknowledge(ref)?.let { expire(it) }
  }

  private suspend fun expire(notice: Notice, entry: String? = null) {
    delay(noticeMillis)
    mutableState.update {
      val stale = it.notice !== notice
      it.copy(
        notice = if (stale) it.notice else null,
        pressed = if (entry == null || stale) it.pressed else it.pressed - entry
      )
    }
  }

  fun press(drawn: Drawn, keys: List<String>) {
    viewModelScope.launch { pressAndExpire(drawn, keys) }
  }

  suspend fun pressAndExpire(drawn: Drawn, keys: List<String>) {
    send(drawn, keys)?.let { expire(it.notice, it.entry) }
  }

  suspend fun pressNow(drawn: Drawn, keys: List<String>): Notice? = send(drawn, keys)?.notice

  private suspend fun send(drawn: Drawn, keys: List<String>): Receipt? {
    val state = mutableState.value
    if (drawn.entry != state.openKey() || !ready()) return null
    val entry =
      state.entries.firstOrNull {
        it.key == drawn.entry && it.need.kind in SCREEN_KINDS
      } ?: return null
    val worker = entry.need.kind == "worker"
    val ref = drawn.ref ?: return null
    val guard = drawn.keys
    if (guard == null || entry.key in state.pressing) return null
    mutableState.update { it.noticed(null).copy(pressing = it.pressing + entry.key) }
    try {
      if (worker) {
        val body = buildJsonObject {
          put("key", keys.joinToString(" "))
          put("revision", guard.revision)
          put("after", guard.pressed)
          if (guard.digest.isNotEmpty()) put("screen", guard.digest)
        }
        client.write("attempt/$ref/keys", body.toString(), JsonElement.serializer())
        refresh()
      } else {
        val body = buildJsonObject {
          put("keys", JsonArray(keys.map(::JsonPrimitive)))
          put("revision", guard.revision)
          put("digest", guard.digest)
          put("after", guard.pressed)
          put("ref", ref)
        }
        when (val sent = client.write("supervisor/keys", body.toString(), Status.serializer())) {
          is Write.Updated -> apply(sent.envelope)
          is Write.Accepted -> refresh()
        }
      }
      return pressed(entry, keys, ref)
    } catch (_: BoardError.AppliedUnread) {
      refresh()
      return pressed(entry, keys, ref)
    } catch (error: BoardError) {
      if (error == BoardError.Unpaired) {
        mutableState.update { it.copy(unpaired = true) }
        return null
      }
      val notice =
        if (error is BoardError.Conflict) Notice(ref, SCREEN_MOVED)
        else Notice(ref, pressRefusal(ref, error))
      if (error is BoardError.Conflict) refresh()
      mutableState.update { it.noticed(notice).copy(open = if (it.openKey() == entry.key) entry.key else it.open) }
      arm()
      return Receipt(notice, entry.key)
    } finally {
      mutableState.update { it.copy(pressing = it.pressing - entry.key) }
    }
  }

  private fun pressed(entry: Entry, keys: List<String>, ref: String): Receipt {
    val keysText = keys.joinToString(" ")
    val notice = Notice(ref, "Sent $keysText to $ref")
    mutableState.update {
      it.copy(
        open = if (it.openKey() == entry.key) "" else it.open,
        finished = if (it.openKey() == entry.key) entry.key else it.finished,
        pressed = mapOf(entry.key to "Sent $keysText · waiting…"),
        notice = notice
      )
    }
    arm()
    return Receipt(notice, entry.key)
  }

  fun force(drawn: Drawn) {
    viewModelScope.launch { forceNow(drawn) }
  }

  suspend fun forceNow(drawn: Drawn): Notice? {
    val ref = drawn.ref ?: return null
    mutableState.update { it.noticed(null) }
    val state = mutableState.value
    val current = state.entries.firstOrNull { it.key == drawn.entry && it.key == state.openKey() }
    val moved = Notice(ref, "$ref moved; nothing was typed.")
    if (current == null || state.drawn(current) != drawn) {
      refresh()
      mutableState.update { it.noticed(moved) }
      return moved
    }
    val body = buildJsonObject { put("ref", ref) }
    val typed = Notice(ref, "Typed the queued messages to $ref.")
    val notice =
      try {
        when (val sent = client.write("supervisor/force", body.toString(), Status.serializer())) {
          is Write.Updated -> apply(sent.envelope)
          is Write.Accepted -> refresh()
        }
        typed
      } catch (_: BoardError.AppliedUnread) {
        refresh()
        typed
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) mutableState.update { it.copy(unpaired = true) }
        if (error is BoardError.Conflict) {
          refresh()
          moved
        } else {
          Notice(
            ref,
            when (error) {
              BoardError.Lost,
              BoardError.TimedOut -> "Not sure the messages reached $ref."
              else -> "Could not type the queued messages."
            }
          )
        }
      }
    mutableState.update { it.noticed(notice) }
    return notice
  }

  fun tick() {
    viewModelScope.launch { tickOnce()?.let { expire(it) } }
  }

  fun interrupt() {
    viewModelScope.launch { controlAndExpire(HeadControl.Interrupt) }
  }

  fun resume() {
    viewModelScope.launch { controlAndExpire(HeadControl.Resume) }
  }

  fun start(account: String? = null) {
    viewModelScope.launch { controlAndExpire(HeadControl.Start, account) }
  }

  fun stop() {
    viewModelScope.launch { stopNow() }
  }

  suspend fun stopNow() {
    val note = controlNow(HeadControl.Stop)
    if (note != null) {
      expireHead(note)
      return
    }
    val until = mutableState.value.stopArmedUntil ?: return
    delay(stopArmMillis)
    mutableState.update {
      if (it.stopArmedUntil == until) it.copy(stopArmedUntil = null) else it
    }
  }

  suspend fun controlAndExpire(action: HeadControl, account: String? = null): HeadNote? {
    val note = controlNow(action, account = account) ?: return null
    expireHead(note)
    return note
  }

  suspend fun controlNow(action: HeadControl, now: Long = nowMillis(), account: String? = null): HeadNote? {
    val held = mutableState.value
    if (held.controlBusy != null) return null
    val supervisor = held.supervisor
    if (action != HeadControl.Start && supervisor == null) return null
    if (action == HeadControl.Stop) {
      val press = stopPress(held.stopArmedUntil, now, stopArmMillis)
      if (!press.send) {
        mutableState.update { it.copy(stopArmedUntil = press.armedUntil) }
        return null
      }
    }
    mutableState.update { it.copy(controlBusy = action, stopArmedUntil = null, headNote = null) }
    val note =
      try {
        val body = controlBody(action, supervisor?.ref.orEmpty(), account)
        when (val sent = client.write(controlPath(action), body, Status.serializer())) {
          is Write.Updated -> {
            apply(sent.envelope)
            controlNote(sent.envelope.receipt, sent.envelope.warn)
          }
          is Write.Accepted -> {
            refresh()
            controlNote(sent.receipt, sent.warn)
          }
        }
      } catch (error: BoardError.AppliedUnread) {
        refresh()
        controlNote(error.receipt, error.warn)
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) {
          mutableState.update { it.copy(unpaired = true) }
          null
        } else {
          if (error is BoardError.Conflict ||
            error is BoardError.NotFound ||
            error in HOST_LEVEL
          ) {
            refresh()
          }
          newHeadNote(
            headFailure(action, error),
            Tone.Fail,
            error.warn?.takeIf(String::isNotEmpty)
          )
        }
      } finally {
        mutableState.update { it.copy(controlBusy = null) }
      }
    if (note != null) mutableState.update { it.copy(headNote = note) }
    return note
  }

  private fun controlNote(receipt: String?, warn: String?): HeadNote? {
    val shownWarn = warn?.takeIf(String::isNotEmpty)
    return if (receipt.isNullOrEmpty() && shownWarn == null) null
    else newHeadNote(receipt.orEmpty(), Tone.Neutral, shownWarn)
  }

  private fun newHeadNote(text: String, tone: Tone, warn: String?): HeadNote =
    HeadNote(text, tone, warn, noteTokens.incrementAndGet())

  private suspend fun expireHead(note: HeadNote) {
    delay(headNoteMillis(note, receiptMillis, errorMillis, warnMillis))
    mutableState.update {
      if (it.headNote?.token == note.token) it.copy(headNote = null) else it
    }
  }

  suspend fun tickOnce(): Notice? {
    val state = mutableState.value
    val deadline = state.deadline() ?: return null
    val left = remaining(deadline, boardNow())
    if (left != null) {
      mutableState.update { it.copy(left = left) }
      return null
    }
    denied = deadline
    val entries = state.entries
    val ref =
      entries.firstOrNull { it.key == state.openKey() && it.need.kind == "worker" }?.need?.ref
        ?: state.supervisor?.ref
        ?: entries.firstOrNull { it.need.kind == "blocked" }?.need?.ref
    val notice = Notice(ref.orEmpty(), SCREEN_DENIED)
    mutableState.update { it.noticed(notice).copy(deadline = null, left = null) }
    refresh()
    return notice
  }

  private fun arm() {
    val shown = mutableState.value.openKey()
    if (shown != opened) {
      opened = shown
      openedAt = elapsed()
    }
    val deadline = mutableState.value.deadline()?.takeIf { it != denied }
    val left = deadline?.let { remaining(it, boardNow()) }
    if (deadline != null && left == null) denied = deadline
    mutableState.update { it.copy(deadline = if (left == null) null else deadline, left = left) }
  }

  private fun apply(envelope: Envelope<Status>) {
    mutableState.update { it.filled(envelope.data, it.name ?: envelope.fleet.name) }
    arm()
  }

  suspend fun acknowledge(ref: String): Notice? {
    if (mutableState.value.marking.contains(ref)) return null
    mutableState.update { it.noticed(null).copy(marking = it.marking + ref) }
    val notice =
      try {
        client.write("report/$ref/ack", null, JsonElement.serializer())
        null
      } catch (_: BoardError.AppliedUnread) {
        null
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) {
          mutableState.update { it.copy(unpaired = true, marking = it.marking - ref) }
          return null
        }
        Notice(ref, refusal(ref, error))
      }
    if (notice != null) mutableState.update { it.copy(marking = it.marking - ref) }
    refresh()
    mutableState.update { it.noticed(notice) }
    return notice
  }

  private suspend fun settle() {
    val shown = settling.open(tray.shown())
    if (shown.isEmpty()) return
    var gone = settledNow(shown) ?: return
    if (gone.any { !it.startsWith("$fleet/d") }) gone = gone.intersect(settledNow(shown) ?: return)
    val still = tray.shown()
    gone.filter { still[it] == shown[it] }.forEach(tray::remove)
  }

  private suspend fun settledNow(shown: Map<String, Long>): Set<String>? =
    try {
      val status = client.read("status", Status.serializer()).data
      settling.settled(shown, status.needs, status.supervisor?.status == "running")
    } catch (_: BoardError) {
      null
    }

  suspend fun refresh() =
    lock.withLock {
      val now = clock()
      var answered = false
      try {
        when (val poll = client.status()) {
          is Poll.Changed -> {
            mutableState.update { it.filled(poll.envelope.data, poll.envelope.fleet.name) }
            arm()
          }
          Poll.Unchanged ->
            mutableState.update { it.copy(unpaired = false, band = null, reachable = true) }
        }
        downSince = null
        answered = true
      } catch (error: BoardError) {
        when (error) {
          BoardError.Unpaired ->
            mutableState.update { it.copy(unpaired = true, band = null, reachable = false) }
          in HOST_LEVEL -> {
            downSince = if (error in UNREACHABLE) downSince ?: now else null
            mutableState.update { it.copy(band = band(error, host(), downSince), reachable = false) }
          }
          else -> mutableState.update { it.copy(band = Band("The Board's answer could not be read.")) }
        }
      }
      if (answered) settle()
      if (answered && mutableState.value.tab == Tab.Tasks && !tasksLock.isLocked) loadTasks()
    }
}
