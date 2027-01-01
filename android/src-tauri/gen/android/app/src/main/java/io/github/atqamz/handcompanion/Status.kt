package io.github.atqamz.handcompanion

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable data class Gauge(val text: String, val level: String, val pct: Int)

@Serializable data class AskOption(val label: String, val keys: List<String>)

@Serializable data class Ask(val question: String, val options: List<AskOption>)

@Serializable data class Keys(val revision: Long, val digest: String, val pressed: Long)

@Serializable
data class NeedKeys(
  val options: List<AskOption>,
  val revision: Long,
  val digest: String,
  val pressed: Long
)

@Serializable
data class Supervisor(
  val ref: String,
  val harness: String,
  val model: String? = null,
  val effort: String? = null,
  val status: String,
  val live: Boolean,
  val pending: Int,
  val resumable: Boolean,
  val blocked: Boolean = false,
  val keys: Keys? = null,
  val ask: Ask? = null,
  val held: Boolean = false,
  val switching: String? = null,
  val reason: String? = null,
  @SerialName("resume_hold") val resumeHold: String? = null,
  val account: String = ""
)

@Serializable data class NeedAttempt(val harness: String? = null, val account: String = "")

@Serializable
data class Need(
  val kind: String,
  val ref: String? = null,
  val title: String? = null,
  val word: String,
  val tone: String,
  val task: String? = null,
  val decision: String? = null,
  val report: String? = null,
  val attempt: String? = null,
  @SerialName("attempt_meta") val attemptMeta: NeedAttempt? = null,
  val headline: String? = null,
  val status: String? = null,
  @SerialName("created_at") val createdAt: String? = null,
  val excerpt: String? = null,
  val cut: Boolean = false,
  @SerialName("deny_at") val denyAt: String? = null,
  val options: List<AskOption>? = null,
  val keys: NeedKeys? = null
)

@Serializable
data class Needs(
  val waiting: Int,
  val more: Int,
  val worst: String? = null,
  @SerialName("worst_word") val worstWord: String? = null,
  @SerialName("worst_count") val worstCount: Int,
  val cleared: String? = null,
  val summary: String? = null,
  val items: List<Need>
)

@Serializable
data class TaskCounts(val active: Int, val inbox: Int, val done: Int, val abandoned: Int)

@Serializable data class TaskWaits(val due: String, val note: String = "")

@Serializable
data class TaskRow(
  val ref: String,
  val title: String,
  val state: String,
  val status: String = "",
  val parent: String = "",
  val waits: TaskWaits? = null,
  val attempt: RowAttempt? = null
)

@Serializable data class RowAttempt(val status: String = "", val machine: String = "")

@Serializable
data class Machine(
  val name: String,
  val state: String,
  val working: Int = 0,
  @SerialName("open_orders") val openOrders: Int = 0,
  @SerialName("last_seen") val lastSeen: String = "",
  @SerialName("needs_update") val needsUpdate: Boolean = false
)

@Serializable data class TaskGroup(val name: String, val count: Int, val tasks: List<TaskRow>)

@Serializable
data class Tasks(
  val all: Boolean = false,
  val hidden: Int = 0,
  @SerialName("finished_count") val finishedCount: Int = 0,
  val groups: List<TaskGroup> = emptyList()
)

@Serializable
data class Status(
  val supervisor: Supervisor? = null,
  @SerialName("agent_state") val agentState: String,
  @SerialName("composer_hint") val composerHint: String,
  val pill: String,
  val line: String,
  val gauge: Gauge,
  val compactions: Int,
  val needs: Needs,
  val tasks: TaskCounts,
  val projects: Int,
  val limits: List<Limit> = emptyList(),
  val shares: List<Share> = emptyList(),
  val machines: List<Machine> = emptyList()
)

@Serializable
data class Limit(
  val harness: String,
  val provider: String,
  val since: String,
  val until: String? = null,
  val stopped: List<String> = emptyList(),
  val account: String = ""
)

@Serializable
data class Share(
  val harness: String,
  val account: String,
  val held: Boolean,
  val opens: String? = null,
  val stopped: List<String> = emptyList(),
  val spare: String = ""
)

fun accountLabel(harness: String?, account: String?): String {
  val name = harness.orEmpty()
  if (name.isEmpty() || account.isNullOrEmpty() || account == "default") return name
  return "$name ($account)"
}
