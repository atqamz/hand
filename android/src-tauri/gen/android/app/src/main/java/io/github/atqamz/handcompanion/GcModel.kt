package io.github.atqamz.handcompanion

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.util.Locale
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

const val GC_AGE = "30d"
const val GC_MAX_GROUPS = 40

@Serializable
data class GcGroup(
  val path: String,
  val files: Int,
  val bytes: Long,
  val oldest: String = "",
  val task: String = "",
  @SerialName("task_status") val taskStatus: String = "",
  @SerialName("in_use") val inUse: Boolean = false,
  val reason: String = ""
)

@Serializable
data class GcData(
  @SerialName("older_than") val olderThan: String = GC_AGE,
  val groups: List<GcGroup> = emptyList(),
  @SerialName("total_files") val totalFiles: Int = 0,
  @SerialName("total_bytes") val totalBytes: Long = 0,
  val digest: String = ""
)

@Serializable
data class GcRemoved(
  @SerialName("removed_files") val removedFiles: Int = 0,
  @SerialName("removed_bytes") val removedBytes: Long = 0,
  val failed: List<GcFailed> = emptyList()
)

@Serializable data class GcFailed(val path: String, val error: String = "")

data class GcState(
  val data: GcData? = null,
  val shown: List<GcGroup> = emptyList(),
  val ticked: Set<String> = emptySet(),
  val loading: Boolean = true,
  val available: Boolean = true,
  val problem: String? = null,
  val unpaired: Boolean = false,
  val confirming: Boolean = false,
  val deleting: Boolean = false,
  val note: String? = null,
  val noteWarn: Boolean = false
) {
  val hidden get() = (data?.groups?.size ?: 0) - shown.size
  val pickedGroups get() = shown.filter { it.path in ticked }
  val pickedFiles get() = pickedGroups.sumOf { it.files }
  val pickedBytes get() = pickedGroups.sumOf { it.bytes }
}

fun gcSize(bytes: Long): String =
  when {
    bytes < 1 shl 10 -> "$bytes B"
    (bytes + (1 shl 9)) shr 10 < 1 shl 10 -> "${(bytes + (1 shl 9)) shr 10} KiB"
    else -> String.format(Locale.ROOT, "%.1f MiB", bytes / (1 shl 20).toDouble())
  }

fun gcCount(files: Int, bytes: Long) = "$files ${if (files == 1) "file" else "files"} (${gcSize(bytes)})"

internal fun gcShown(data: GcData) = data.groups.sortedByDescending { it.bytes }.take(GC_MAX_GROUPS)

internal fun gcProblem(error: BoardError): String =
  when (error) {
    BoardError.TimedOut -> "The Board did not answer in time."
    BoardError.Lost,
    BoardError.Unreachable,
    BoardError.BoardNotRunning,
    BoardError.NoHost,
    BoardError.Busy -> "The Board could not be reached."
    is BoardError.Conflict -> error.message ?: "The Board is busy with another cleanup."
    is BoardError.Forbidden -> error.message ?: "The Board refused this."
    else -> "The Board's answer could not be read."
  }

internal fun gcDeleteProblem(error: BoardError): String =
  when (error) {
    BoardError.TimedOut,
    BoardError.Lost,
    BoardError.Unreachable,
    BoardError.BoardNotRunning,
    BoardError.NoHost,
    BoardError.Busy ->
      "The Board could not be reached. The files may or may not be deleted; list them again."
    is BoardError.Forbidden -> error.message ?: "The Board refused this delete."
    is BoardError.BadRequest -> error.message ?: "The Board refused this delete."
    is BoardError.Internal -> error.message ?: "The delete failed on the host."
    else -> "The Board's answer could not be read."
  }

class GcModel(private val fleet: String, transport: Transport) : ViewModel() {
  private val mutableState = MutableStateFlow(GcState())
  val state: StateFlow<GcState> = mutableState

  private val client = BoardClient(fleet, transport)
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

  fun toggle(path: String) {
    mutableState.update {
      if (it.deleting) it else it.copy(ticked = if (path in it.ticked) it.ticked - path else it.ticked + path, confirming = false)
    }
  }

  fun ask() {
    mutableState.update { if (it.pickedFiles > 0 && !it.deleting) it.copy(confirming = true) else it }
  }

  fun cancel() {
    mutableState.update { it.copy(confirming = false) }
  }

  fun delete(onDone: suspend () -> Unit = {}) {
    viewModelScope.launch { remove(onDone) }
  }

  suspend fun remove(onDone: suspend () -> Unit = {}) {
    val state = mutableState.value
    val data = state.data
    if (data == null || state.pickedFiles == 0 || state.deleting) return
    if (!lock.tryLock()) return
    try {
      withContext(NonCancellable) {
        mutableState.update { it.copy(deleting = true, confirming = false, note = null) }
        val body =
          buildJsonObject {
              put("older_than", data.olderThan)
              put("groups", buildJsonArray { state.pickedGroups.forEach { add(it.path) } })
              put("expect_files", state.pickedFiles)
              put("expect_bytes", state.pickedBytes)
              put("digest", data.digest)
            }
            .toString()
        val note = post(body)
        if (note != null) onDone()
        read()
        if (note != null) mutableState.update { it.copy(note = note.first, noteWarn = note.second) }
      }
    } finally {
      lock.unlock()
    }
  }

  private suspend fun post(body: String): Pair<String, Boolean>? =
    try {
      when (val written = client.write("gc", body, GcRemoved.serializer())) {
        is Write.Updated -> {
          val done = written.envelope.data
          val failed = done.failed.size
          Pair(
            written.envelope.receipt ?: "Deleted ${gcCount(done.removedFiles, done.removedBytes)}",
            failed > 0 || written.envelope.warn != null
          )
        }
        is Write.Accepted -> Pair(written.receipt ?: "Deleted", written.warn != null)
      }
    } catch (error: BoardError.AppliedUnread) {
      Pair(error.receipt ?: "The delete ran, but the Board's answer could not be read.", true)
    } catch (error: BoardError) {
      when (error) {
        BoardError.Unpaired -> mutableState.update { it.copy(unpaired = true) }
        is BoardError.Conflict ->
          mutableState.update {
            it.copy(
              note =
                "The files changed since the list was made. Nothing was deleted; the list is read again.",
              noteWarn = true
            )
          }
        else -> mutableState.update { it.copy(note = gcDeleteProblem(error), noteWarn = true) }
      }
      null
    }

  private suspend fun read() {
    mutableState.update { it.copy(loading = true, problem = null) }
    try {
      if ("gc" !in client.features()) {
        mutableState.update { it.copy(loading = false, available = false) }
        return
      }
      val data = client.read("gc?older_than=$GC_AGE", GcData.serializer()).data
      val shown = gcShown(data)
      mutableState.update {
        it.copy(
          data = data,
          shown = shown,
          ticked = shown.filter { g -> !g.inUse }.map { g -> g.path }.toSet(),
          loading = false,
          deleting = false,
          available = true,
          problem = null,
          unpaired = false,
          confirming = false
        )
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (error == BoardError.Unpaired) it.copy(loading = false, deleting = false, unpaired = true)
        else it.copy(loading = false, deleting = false, problem = gcProblem(error))
      }
    }
  }
}
