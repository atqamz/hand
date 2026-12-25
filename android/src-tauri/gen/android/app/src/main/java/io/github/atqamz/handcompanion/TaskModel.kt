package io.github.atqamz.handcompanion

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

@Serializable
data class TaskInfo(
  val ref: String,
  val title: String,
  val goal: String = "",
  val project: String = "",
  val status: String = "",
  val parent: String = "",
  @SerialName("created_at") val createdAt: String = "",
  @SerialName("updated_at") val updatedAt: String = "",
  @SerialName("finished_at") val finishedAt: String = ""
)

@Serializable data class TaskDeliverable(val ref: String, val kind: String, val href: String = "")

@Serializable
data class TaskDecision(
  val ref: String,
  val task: String,
  val status: String,
  val pill: String = "",
  val headline: String,
  val question: String = "",
  val answer: String = "",
  @SerialName("answered_by") val answeredBy: String = "",
  @SerialName("created_at") val createdAt: String = "",
  @SerialName("closed_at") val closedAt: String = ""
)

@Serializable
data class TaskReport(
  val ref: String,
  val task: String,
  val attempt: String,
  val status: String,
  val summary: String,
  val body: String,
  @SerialName("created_at") val createdAt: String,
  @SerialName("acked_at") val ackedAt: String = "",
  @SerialName("acked_by") val ackedBy: String = ""
)

@Serializable
data class TaskAttempt(
  val ref: String,
  val task: String,
  val harness: String,
  val account: String = "",
  val model: String = "",
  val effort: String = "",
  val status: String,
  val state: String,
  val reason: String = "",
  val branch: String = "",
  @SerialName("created_at") val createdAt: String,
  @SerialName("ended_at") val endedAt: String = ""
)

@Serializable
data class TaskEvent(
  val seq: Long,
  val at: String,
  val kind: String,
  val detail: String = "",
  val task: String = ""
)

@Serializable
data class TaskDetail(
  val task: TaskInfo,
  val pill: String,
  val delivered: List<TaskDeliverable> = emptyList(),
  val waits: TaskWaits? = null,
  @SerialName("open_decisions") val openDecisions: List<TaskDecision> = emptyList(),
  val decisions: List<TaskDecision> = emptyList(),
  val unread: List<TaskReport> = emptyList(),
  val reports: List<TaskReport> = emptyList(),
  @SerialName("more_reports") val moreReports: Boolean = false,
  val attempts: List<TaskAttempt> = emptyList(),
  val events: List<TaskEvent> = emptyList(),
  @SerialName("more_events") val moreEvents: Boolean = false,
  val children: List<TaskRow> = emptyList()
)

@Serializable
data class ReportDetail(
  val report: TaskReport,
  val task: TaskInfo,
  val delivered: List<TaskDeliverable> = emptyList()
)

sealed interface Waiting {
  val ref: String

  data class Asked(val decision: TaskDecision) : Waiting {
    override val ref get() = decision.ref
  }

  data class Unread(val report: TaskReport) : Waiting {
    override val ref get() = report.ref
  }
}

fun waitingFirst(before: List<Waiting>, detail: TaskDetail): List<Waiting> {
  val decisions = (detail.decisions + detail.openDecisions).associateBy { it.ref }
  val reports = (detail.reports + detail.unread).associateBy { it.ref }
  val kept =
    before.mapNotNull { item ->
      when (item) {
        is Waiting.Asked -> decisions[item.ref]?.let(Waiting::Asked)
        is Waiting.Unread ->
          (reports[item.ref] ?: item.report.takeIf { it.ackedAt.isNotEmpty() })?.let(Waiting::Unread)
      }
    }
  val shown = kept.mapTo(HashSet()) { it.ref }
  val new = detail.openDecisions.map(Waiting::Asked) + detail.unread.map(Waiting::Unread)
  return kept + new.filter { it.ref !in shown }
}

data class TaskState(
  val detail: TaskDetail? = null,
  val loading: Boolean = true,
  val failed: Boolean = false,
  val refused: String? = null,
  val unpaired: Boolean = false,
  val marking: Set<String> = emptySet(),
  val errors: Map<String, String> = emptyMap(),
  val notice: String? = null,
  val waiting: List<Waiting> = detail?.let { waitingFirst(emptyList(), it) }.orEmpty(),
  val history: Boolean = false
)

enum class TaskBody {
  Loading,
  Failed,
  Refused,
  Content
}

fun taskBody(state: TaskState) =
  when {
    state.refused != null -> TaskBody.Refused
    state.detail != null -> TaskBody.Content
    state.failed -> TaskBody.Failed
    else -> TaskBody.Loading
  }

fun reportFill(status: String) =
  when (status) {
    "blocked",
    "failed",
    "failing" -> Tone.Fail
    "done",
    "passing" -> Tone.Pass
    else -> Tone.Neutral
  }

fun reportTone(status: String) =
  when (status) {
    "blocked",
    "failed",
    "failing" -> Tone.Fail
    "progress",
    "waiting" -> Tone.Wait
    "done",
    "passing" -> Tone.Pass
    else -> Tone.Neutral
  }

fun eventWords(kind: String) = kind.replace('.', ' ').replace('_', ' ')

fun attemptTitle(attempt: TaskAttempt) =
  attemptTitle(attempt.harness, attempt.account, attempt.model, attempt.effort)

fun attemptTitle(attempt: AttemptRecord) =
  attemptTitle(attempt.harness, attempt.account, attempt.model, attempt.effort)

private fun attemptTitle(harness: String, account: String, model: String, effort: String) =
  listOf(accountLabel(harness, account), model, effort)
    .filter(String::isNotEmpty)
    .joinToString(" · ")

fun attemptMeta(attempt: TaskAttempt) =
  listOfNotNull(attempt.status.takeIf(String::isNotEmpty), localTime(attempt.createdAt))
    .joinToString(" · ")

fun fileBadge(name: String): String {
  val extension = name.substringAfterLast('.', "")
  return extension.uppercase().takeIf { it.isNotEmpty() && it.length <= 4 } ?: "FILE"
}

sealed interface ThreadTarget {
  data class Task(val ref: String) : ThreadTarget

  data class Decision(val ref: String) : ThreadTarget

  data class Attempt(val ref: String) : ThreadTarget

  data class Report(val ref: String) : ThreadTarget

  data class Doc(val path: String) : ThreadTarget

  data class Browser(val url: String) : ThreadTarget

  data object None : ThreadTarget
}

internal fun isRef(ref: String, letter: Char) =
  ref.length > 1 && ref[0] == letter && ref.drop(1).all(Char::isDigit)

fun refTarget(ref: String): ThreadTarget =
  when {
    isRef(ref, 't') -> ThreadTarget.Task(ref)
    isRef(ref, 'd') -> ThreadTarget.Decision(ref)
    isRef(ref, 'a') -> ThreadTarget.Attempt(ref)
    isRef(ref, 'r') -> ThreadTarget.Report(ref)
    else -> ThreadTarget.None
  }

fun reportTarget(report: TaskReport) = refTarget(report.ref)

fun pathTarget(path: String): ThreadTarget {
  val value = path.removePrefix("file:")
  if (value.isEmpty() || value.startsWith("/") || value.startsWith("~/") || DRIVE.containsMatchIn(value)) {
    return ThreadTarget.None
  }
  return docTarget(value)
}

internal fun docTarget(path: String): ThreadTarget {
  val segments = path.trimEnd('/').split('/')
  if (segments.any { it.isEmpty() || it == "." || it == ".." || '\\' in it || it.any(Char::isISOControl) }) {
    return ThreadTarget.None
  }
  return ThreadTarget.Doc(segments.joinToString("/"))
}

internal fun hrefPath(href: String): String? {
  val value = href.substringBefore('#').substringBefore('?')
  if (!value.startsWith("/doc/")) return null
  return try {
    java.net.URLDecoder.decode(value.removePrefix("/doc/").replace("+", "%2B"), "UTF-8")
  } catch (_: IllegalArgumentException) {
    null
  }
}

private val DRIVE = Regex("^[A-Za-z]:[\\\\/]")

fun deliverableTarget(deliverable: TaskDeliverable): ThreadTarget =
  when (deliverable.kind) {
    "file" -> hrefPath(deliverable.href)?.let(::docTarget) ?: ThreadTarget.None
    else -> externalTarget(deliverable.ref)
  }

fun pushTask(path: String, ref: String) = if (path.isEmpty()) ref else "$path\n$ref"

fun popTask(path: String) = path.substringBeforeLast('\n', "")

fun currentTask(path: String) = path.substringAfterLast('\n').takeIf(String::isNotEmpty)

fun openPage(pages: String, target: ThreadTarget): String {
  val page =
    when (target) {
      is ThreadTarget.Task -> target.ref
      is ThreadTarget.Decision -> target.ref
      is ThreadTarget.Attempt -> target.ref
      is ThreadTarget.Report -> target.ref
      is ThreadTarget.Doc -> "/${target.path}"
      is ThreadTarget.Browser, ThreadTarget.None -> return pages
    }
  return if (currentTask(pages) == page) pages else pushTask(pages, page)
}

fun pageTarget(page: String) = if (page.startsWith('/')) ThreadTarget.Doc(page.drop(1)) else refTarget(page)

private fun readRefusal(ref: String, error: BoardError) =
  when (error) {
    is BoardError.Conflict -> "$ref is already read."
    BoardError.Lost,
    BoardError.TimedOut -> "Not sure $ref was marked read."
    else -> "Could not mark $ref read."
  }

private fun readError(error: BoardError) =
  when (error) {
    BoardError.Lost,
    BoardError.TimedOut -> "The Board stopped answering."
    BoardError.Busy -> "Your host is busy. Try again."
    BoardError.Unreachable,
    BoardError.NoHost -> CONTROL_UNREACHABLE
    else -> "The Board's answer could not be read."
  }


class TaskModel(
  private val fleet: String,
  private val ref: String,
  transport: Transport,
  private val bus: LiveBus = LiveBus.shared,
  private val pollMillis: Long = POLL_MILLIS,
  private val elapsed: () -> Long = { System.nanoTime() / 1_000_000 }
) : ViewModel() {
  private val mutableState = MutableStateFlow(TaskState())
  val state: StateFlow<TaskState> = mutableState

  private val client = BoardClient(fleet, transport)
  private val lock = Mutex()
  @Volatile private var cursor: String? = null
  @Volatile private var supported: Boolean? = null
  @Volatile private var pending = false
  @Volatile private var movedAt = elapsed()

  private fun change(transform: (TaskState) -> TaskState) {
    val before = placed(mutableState.value)
    mutableState.update(transform)
    if (placed(mutableState.value) != before) movedAt = elapsed()
  }

  private fun placed(state: TaskState) =
    listOf(state.detail?.task, state.detail?.pill, state.detail?.waits, state.waiting, state.errors)

  fun appear() {
    mutableState.update { state ->
      state.copy(waiting = state.detail?.let { waitingFirst(emptyList(), it) }.orEmpty())
    }
    movedAt = elapsed()
  }

  fun toggleHistory() = mutableState.update { it.copy(history = !it.history) }

  suspend fun run() {
    pending = false
    val since = bus.stream(fleet)
    load()
    if (ended()) return
    if (!eventsSupported()) return poll()
    coroutineScope {
      launch { bus.recover(fleet, since, pollMillis, ::ended, ::load) }
      bus.events.filter { it.fleet == fleet }.collect(::reduce)
    }
  }

  private fun ended() = mutableState.value.unpaired || mutableState.value.refused != null

  suspend fun poll(): Nothing {
    while (true) {
      delay(pollMillis)
      load()
    }
  }

  suspend fun load() {
    do {
      pending = false
      lock.withLock {
        try {
          apply(client.readSince("task/$ref", cursor, TaskDetail.serializer()))
        } catch (_: BoardError.BadCursor) {
          cursor = null
          try {
            apply(client.readSince("task/$ref", null, TaskDetail.serializer()))
          } catch (error: BoardError) {
            failed(error)
          }
        } catch (error: BoardError) {
          failed(error)
        }
      }
    } while (pending)
  }

  private fun apply(poll: Poll<TaskDetail>) {
    when (poll) {
      is Poll.Changed -> {
        cursor = poll.envelope.cursor
        change {
          it.copy(
            detail = poll.envelope.data,
            waiting = waitingFirst(it.waiting, poll.envelope.data),
            loading = false,
            failed = false,
            refused = null,
            unpaired = false,
            notice = null
          )
        }
      }
      Poll.Unchanged -> mutableState.update { it.copy(loading = false, failed = false, notice = null) }
    }
  }

  private fun failed(error: BoardError) {
    if (error == BoardError.Unpaired) {
      mutableState.update { it.copy(unpaired = true, loading = false, failed = false, notice = null) }
      return
    }
    if (error is BoardError.NotFound) {
      mutableState.update {
        it.copy(
          loading = false,
          failed = false,
          refused = error.message?.takeIf(String::isNotBlank) ?: "No task $ref."
        )
      }
      return
    }
    mutableState.update {
      it.copy(
        loading = false,
        failed = true,
        notice = if (it.detail != null) readError(error) else it.notice
      )
    }
  }

  private suspend fun eventsSupported(): Boolean {
    if (supported == true) return true
    val events =
      try {
        "events" in client.features()
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) mutableState.update { it.copy(unpaired = true) }
        error != BoardError.Unpaired
      }
    if (events) supported = true
    return events
  }

  internal suspend fun reduce(event: LiveEvent) {
    when (event.topic) {
      "touched" -> if (touched(event.json)) refreshHint()
      "resync" -> if ("tasks" in topics(event.json)) refreshHint()
    }
  }

  private suspend fun refreshHint() {
    if (lock.isLocked) {
      pending = true
      return
    }
    load()
  }

  private fun touched(json: String): Boolean {
    val topics = topics(json)
    val refs = refs(json)
    val tasks = refs["tasks"].orEmpty()
    val detail = mutableState.value.detail ?: return "tasks" in topics && tasks.isEmpty()
    val watchedTasks = setOf(detail.task.ref) + detail.children.map { it.ref }
    val watchedReports = (detail.reports + detail.unread).map { it.ref }.toSet()
    val watchedDecisions = (detail.decisions + detail.openDecisions).map { it.ref }.toSet()
    val watchedAttempts = detail.attempts.map { it.ref }.toSet()
    return tasks.any { it in watchedTasks } ||
      ("tasks" in topics && tasks.isEmpty()) ||
      refs["reports"].orEmpty().any { it in watchedReports } ||
      refs["decisions"].orEmpty().any { it in watchedDecisions } ||
      refs["attempts"].orEmpty().any { it in watchedAttempts }
  }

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

  private fun refs(json: String): Map<String, List<String>> =
    try {
      boardJson
        .parseToJsonElement(json)
        .jsonObject
        .mapNotNull { (name, value) ->
          if (value is JsonArray) name to value.mapNotNull { it.jsonPrimitive.content } else null
        }
        .toMap()
    } catch (_: Exception) {
      emptyMap()
    }

  fun retry() {
    if (!lock.isLocked) viewModelScope.launch { load() }
  }

  fun markRead(report: String) {
    if (elapsed() - movedAt < OPEN_PAUSE_MILLIS) return
    viewModelScope.launch { acknowledge(report) }
  }

  suspend fun acknowledge(report: String): String? {
    if (report in mutableState.value.marking) return null
    change {
      it.copy(marking = it.marking + report, errors = it.errors - report)
    }
    return try {
      when (val written = client.write("report/$report/ack", null, ReportDetail.serializer())) {
        is Write.Updated -> {
          applyRead(written.envelope.data.report)
          null
        }
        is Write.Accepted -> {
          load()
          null
        }
      }
    } catch (_: BoardError.AppliedUnread) {
      load()
      val acked = mutableState.value.detail?.reports?.firstOrNull { it.ref == report }?.ackedAt
      if (!acked.isNullOrEmpty()) {
        null
      } else {
        val message = "Not sure $report was marked read."
        change { it.copy(errors = it.errors + (report to message)) }
        message
      }
    } catch (error: BoardError) {
      if (error == BoardError.Unpaired) {
        mutableState.update { it.copy(unpaired = true) }
        null
      } else {
        val message = readRefusal(report, error)
        change { it.copy(errors = it.errors + (report to message)) }
        message
      }
    } finally {
      change { it.copy(marking = it.marking - report) }
    }
  }

  private fun applyRead(report: TaskReport) {
    change { state ->
      val detail = state.detail ?: return@change state
      val read =
        detail.copy(
          reports = detail.reports.map { if (it.ref == report.ref) report else it },
          unread = detail.unread.filterNot { it.ref == report.ref }
        )
      val waiting = state.waiting.map { if (it is Waiting.Unread && it.ref == report.ref) Waiting.Unread(report) else it }
      state.copy(detail = read, waiting = waitingFirst(waiting, read))
    }
  }
}
