package io.github.atqamz.handcompanion

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.util.TimeZone
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class AlertReceipt(
  val seq: Long,
  val at: String = "",
  val kind: String = "",
  val ref: String = "",
  val text: String = "",
  @SerialName("fetched_at") val fetchedAt: String = "",
  @SerialName("acked_at") val ackedAt: String = "",
  @SerialName("delay_seconds") val delaySeconds: Long? = null,
  val slow: Boolean = false
)

@Serializable
data class AlertStats(
  val total: Int = 0,
  val unacked: Int = 0,
  val slow: Int = 0,
  @SerialName("p50_seconds") val p50: Long? = null,
  @SerialName("p95_seconds") val p95: Long? = null,
  @SerialName("max_seconds") val max: Long? = null
)

@Serializable
data class AlertsData(
  val days: Int = 7,
  @SerialName("slow_after_seconds") val slowAfter: Int = 60,
  val stats: AlertStats = AlertStats(),
  val alerts: List<AlertReceipt> = emptyList()
)

data class AlertsState(
  val data: AlertsData? = null,
  val loading: Boolean = true,
  val problem: String? = null,
  val unpaired: Boolean = false,
  val tooOld: Boolean = false
)

const val ALERTS_TOO_OLD = "This host is too old to list alerts. Update Hand on the host."

const val ALERTS_NONE = "No alerts in the last 7 days."

data class AlertLine(
  val seq: Long,
  val day: String,
  val time: String,
  val title: String,
  val ref: String,
  val detail: String,
  val tone: Tone,
  val mark: String?,
  val opens: AlertOpens?
)

sealed interface AlertOpens {
  data class Page(val target: ThreadTarget) : AlertOpens

  data object Needs : AlertOpens
}

data class AlertsHead(val count: String, val missing: String?, val usual: String?)

private val ALERT_TITLES =
  mapOf(
    "decision.asked" to "Decision asked",
    "attempt.blocked" to "Worker blocked",
    "attempt.quiet" to "Worker went quiet",
    "attempt.limited" to "Worker hit a limit",
    "attempt.failed" to "Worker failed",
    "attempt.exited" to "Worker ended",
    "attempt.interrupted" to "Worker interrupted",
    "supervisor.blocked" to "Supervisor needs you",
    "supervisor.limited" to "Supervisor hit a limit",
    "supervisor.stalled" to "Supervisor stalled",
    "supervisor.rollover" to "Supervisor rollover",
    "runner.unreachable" to "Runner unreachable",
    "mcp.down" to "MCP server failing",
    "update.failed" to "Update failed"
  )

private val FAILED_KINDS = setOf("attempt.failed", "runner.unreachable", "mcp.down", "update.failed")

private val WAITING_KINDS =
  setOf(
    "decision.asked",
    "attempt.blocked",
    "attempt.limited",
    "supervisor.blocked",
    "supervisor.limited",
    "supervisor.stalled",
    "supervisor.rollover"
  )

private val DECISION_HEAD = Regex("^(t\\d+) decision: ")

fun alertDuration(seconds: Long): String {
  val hours = seconds / 3600
  val minutes = seconds % 3600 / 60
  val rest = seconds % 60
  return when {
    hours > 0 -> "${hours}h${minutes}m${rest}s"
    minutes > 0 -> "${minutes}m${rest}s"
    else -> "${rest}s"
  }
}

fun alertOpens(ref: String): AlertOpens? =
  if (ref == "supervisor" || ref.startsWith("runner:")) AlertOpens.Needs
  else refTarget(ref).takeIf { it != ThreadTarget.None }?.let(AlertOpens::Page)

private fun reportAsks(alert: AlertReceipt) =
  alert.kind == "attempt.blocked" && !alert.text.startsWith("${alert.ref} blocked:")

private fun alertTitle(kind: String) =
  ALERT_TITLES[kind] ?: kind.replace('.', ' ').replaceFirstChar(Char::uppercaseChar).ifEmpty { "Alert" }

private fun alertDetail(alert: AlertReceipt) =
  when {
    reportAsks(alert) -> alert.text.removePrefix("${alert.ref} ")
    alert.kind == "decision.asked" -> alert.text.replaceFirst(DECISION_HEAD, "$1: ")
    alert.kind.startsWith("attempt.") ->
      alert.text.removePrefix("${alert.ref} ${alert.kind.substringAfter('.')}:").trimStart()
    else -> alert.text
  }

private fun alertTone(kind: String) =
  when (kind) {
    in FAILED_KINDS -> Tone.Fail
    in WAITING_KINDS -> Tone.Wait
    else -> Tone.Neutral
  }

private fun alertMark(alert: AlertReceipt) =
  when {
    alert.ackedAt.isEmpty() -> "not received"
    alert.slow -> alert.delaySeconds?.let { "${alertDuration(it)} late" }
    else -> null
  }

fun alertLine(alert: AlertReceipt, zone: TimeZone): AlertLine {
  val opens = alertOpens(alert.ref)
  return AlertLine(
    alert.seq,
    chatDay(alert.at, zone),
    chatClock(alert.at, zone),
    if (reportAsks(alert)) "Worker needs you" else alertTitle(alert.kind),
    if (opens is AlertOpens.Page) alert.ref else "",
    alertDetail(alert),
    alertTone(alert.kind),
    alertMark(alert),
    opens
  )
}

fun alertsHead(data: AlertsData) =
  AlertsHead(
    "${data.stats.total} in ${data.days} days",
    data.stats.unacked.takeIf { it > 0 }?.let { "$it not received" },
    data.stats.p50?.let { "usual delay ${alertDuration(it)}" }
  )

fun alertsNewestFirst(data: AlertsData): AlertsData =
  data.copy(alerts = data.alerts.sortedByDescending { it.seq })

class AlertsModel(
  fleet: String,
  transport: Transport,
  io: CoroutineDispatcher = Dispatchers.IO
) : ViewModel() {
  private val mutableState = MutableStateFlow(AlertsState())
  val state: StateFlow<AlertsState> = mutableState

  private val client = BoardClient(fleet, transport, io)
  private val lock = Mutex()

  fun reload() {
    viewModelScope.launch { load() }
  }

  suspend fun load() {
    if (!lock.tryLock()) return
    try {
      withContext(NonCancellable) { read() }
    } finally {
      lock.unlock()
    }
  }

  private suspend fun read() {
    mutableState.update { it.copy(loading = true, problem = null, tooOld = false, unpaired = false) }
    try {
      if ("alerts" !in client.features()) {
        mutableState.update { it.copy(loading = false, tooOld = true, data = null) }
        return
      }
      val data = alertsNewestFirst(client.read("alerts", AlertsData.serializer()).data)
      mutableState.update {
        it.copy(data = data, loading = false, problem = null, unpaired = false, tooOld = false)
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (error == BoardError.Unpaired) it.copy(loading = false, unpaired = true)
        else it.copy(loading = false, problem = historyProblem(error))
      }
    }
  }
}
