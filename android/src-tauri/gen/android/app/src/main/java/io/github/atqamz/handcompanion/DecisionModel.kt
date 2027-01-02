package io.github.atqamz.handcompanion

import android.content.SharedPreferences
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.add
import kotlinx.serialization.json.put

@Serializable
data class ChoiceOption(
  val key: String,
  val label: String,
  val note: String = "",
  val value: String,
  val recommended: Boolean = false,
  val other: Boolean = false,
  val picture: Picture? = null
)

@Serializable
data class DecisionInfo(
  val status: String,
  val headline: String,
  val answer: String = "",
  @SerialName("answered_by") val answeredBy: String = "",
  @SerialName("created_at") val createdAt: String? = null,
  val pr: DecisionPr? = null,
  val multi: Boolean = false
)

@Serializable
data class DecisionPr(
  val url: String,
  val commit: String,
  val checks: String,
  val approve: String = "",
  val override: Boolean = false,
  @SerialName("note_below") val noteBelow: Boolean = false
)

fun checksText(checks: String) =
  when (checks) {
    "green" -> "checks green"
    "red" -> "checks red"
    "running" -> "checks running"
    else -> "no checks reported"
  }

fun checksTone(checks: String) =
  when (checks) {
    "green" -> Tone.Pass
    "red" -> Tone.Fail
    "running" -> Tone.Wait
    else -> Tone.Neutral
  }

@Serializable data class DecisionTask(val ref: String, val title: String)

@Serializable
data class DecisionDetail(
  val decision: DecisionInfo,
  val task: DecisionTask,
  val body: String,
  val options: List<ChoiceOption> = emptyList()
)

data class DecisionState(
  val detail: DecisionDetail? = null,
  val picked: String? = null,
  val picks: List<String> = emptyList(),
  val note: String = "",
  val sending: Boolean = false,
  val message: String? = null,
  val unpaired: Boolean = false,
  val failed: Boolean = false,
  val pictures: Boolean = false,
  val attached: List<Attached> = emptyList(),
  val uploading: List<String> = emptyList(),
  val attachError: String = ""
) {
  val answered = detail != null && detail.decision.status != "open"
  private val multi = detail?.decision?.multi == true
  val chosen = detail?.options.orEmpty().filter { if (multi) it.key in picks else it.key == picked }
  val other = chosen.any { it.other }
  val ready = !((chosen.isEmpty() || other) && note.isBlank() && (chosen.isNotEmpty() || !pictures || attached.isEmpty()))
  val sendLabel =
    when {
      sending -> "Sending…"
      !ready && (other || detail?.options.isNullOrEmpty()) -> "Write your answer"
      !ready -> if (multi) "Pick one or more" else "Pick one"
      detail?.options.isNullOrEmpty() -> "Send answer"
      chosen.all { it.other } -> "Send your own answer"
      else -> "Send: " + chosen.joinToString(", ") { it.label }
    }
}

interface Drafts {
  fun read(fleet: String, ref: String): String

  fun write(fleet: String, ref: String, note: String)
}

class PrefsDrafts(private val prefs: SharedPreferences) : Drafts {
  override fun read(fleet: String, ref: String) = prefs.getString("$fleet/$ref", null).orEmpty()

  override fun write(fleet: String, ref: String, note: String) =
    prefs.edit().apply { if (note.isEmpty()) remove("$fleet/$ref") else putString("$fleet/$ref", note) }.apply()
}

private val optionLine = Regex("""^\s*(\d+|[A-Z])[.)]\s+(.+)$""")

fun prose(body: String, options: List<ChoiceOption>): String {
  if (options.isEmpty()) return body
  val left = options.associate { it.key to (it.picture != null) }.toMutableMap()
  var fence = ""
  val lines = body.lines()
  val keep = mutableListOf<String>()
  var i = 0
  while (i < lines.size) {
    val line = lines[i]
    i++
    val t = line.trimStart()
    if (fence.isEmpty()) {
      fence = opensFence(t)
      if (fence.isEmpty()) {
        val drawn = optionLine.find(line)?.groupValues?.get(1)?.let(left::remove)
        if (drawn != null) {
          if (drawn && i < lines.size && pictureLine(lines[i]) != null) i++
          continue
        }
      }
    } else if (closesFence(t, fence)) {
      fence = ""
    }
    keep += line
  }
  return keep.joinToString("\n").trim()
}

fun chosenKeys(options: List<ChoiceOption>, answer: String, multi: Boolean = false, pr: DecisionPr? = null): List<String> {
  if (pr?.noteBelow == true) return emptyList()
  val first = answer.substringBefore('\n')
  options.firstOrNull { it.value.trim() == first.trim() }?.let { return listOf(it.key) }
  if (!multi) {
    if (pr != null) return emptyList()
    val key = optionLine.find(first)?.groupValues?.get(1)
    return listOfNotNull(key?.takeIf { chosen -> options.any { it.key == chosen } })
  }
  val keys = mutableListOf<String>()
  var rem = first
  while (rem.isNotEmpty()) {
    val match =
      options
        .filter { rem.startsWith(it.value) && (rem.length == it.value.length || rem.startsWith(it.value + "; ")) }
        .maxByOrNull { it.value.length } ?: break
    if (match.key !in keys) keys += match.key
    rem = rem.removePrefix(match.value).removePrefix("; ")
  }
  return if (rem.isEmpty()) keys else emptyList()
}

fun chosenKey(options: List<ChoiceOption>, answer: String): String? = chosenKeys(options, answer).firstOrNull()

fun answerNote(options: List<ChoiceOption>, answer: String, pr: DecisionPr? = null) =
  if (chosenKeys(options, answer, pr = pr).isEmpty()) answer.trim()
  else answer.substringAfter('\n', "").trim()

private fun sendRefusal(ref: String, error: BoardError) =
  when (error) {
    BoardError.Lost,
    BoardError.TimedOut -> "Not sure $ref was sent. The answer may have been sent."
    BoardError.Busy -> "Your host is busy. Try again."
    else -> "Could not send $ref."
  }

class DecisionModel(
  private val fleet: String,
  private val ref: String,
  transport: Transport,
  private val drafts: Drafts,
  private val io: CoroutineDispatcher = Dispatchers.IO,
  uploads: Uploads = CoreUploads,
  private val onWarn: (String) -> Unit = {}
) : ViewModel() {
  private val mutableState = MutableStateFlow(DecisionState(note = drafts.read(fleet, ref)))
  val state: StateFlow<DecisionState> = mutableState

  private val client = BoardClient(fleet, transport, io, uploads)
  private val uploadLock = Mutex()
  private var warned: String? = null

  fun pick(key: String) = mutableState.update {
    if (it.detail?.decision?.multi == true) {
      val picks = if (key in it.picks) it.picks - key else it.picks + key
      it.copy(picks = picks, message = null)
    } else {
      it.copy(picked = key, message = null)
    }
  }

  fun edit(note: String) {
    drafts.write(fleet, ref, note)
    mutableState.update { it.copy(note = note) }
  }

  fun reload() {
    viewModelScope.launch {
      load()
      checkPictures()
    }
  }

  suspend fun checkPictures() {
    if (mutableState.value.pictures) return
    val listed =
      try {
        ANSWER_PICTURES in client.features()
      } catch (_: BoardError) {
        false
      }
    mutableState.update { it.copy(pictures = listed) }
  }

  fun attach(picks: List<Pick>) {
    viewModelScope.launch { attachNow(picks) }
  }

  suspend fun attachNow(picks: List<Pick>) {
    uploadLock.withLock { picks.forEach { attachOne(it) } }
  }

  fun attachProblem(message: String) = mutableState.update { it.copy(attachError = message) }

  private suspend fun attachOne(pick: Pick) {
    if (mutableState.value.sending) return
    val picked =
      try {
        withContext(io) { pick() }
      } catch (error: CancellationException) {
        throw error
      } catch (_: Exception) {
        attachProblem("Could not read that picture.")
        return
      }
    val label = picked.name
    if (mutableState.value.attached.size >= MAX_ATTACHED) {
      attachProblem("At most $MAX_ATTACHED pictures in one answer.")
      return
    }
    if (picked.size > MAX_UPLOAD_BYTES) {
      attachProblem("$label is over 10 MiB.")
      return
    }
    mutableState.update { it.copy(uploading = it.uploading + label, attachError = "") }
    try {
      val bytes = withContext(io) { picked.read() }
      if (bytes.size > MAX_UPLOAD_BYTES) {
        attachProblem("$label is over 10 MiB.")
        return
      }
      val file = client.upload(label, bytes)
      mutableState.update { it.copy(attached = it.attached + file, message = null) }
    } catch (error: BoardError) {
      if (error == BoardError.Unpaired) mutableState.update { it.copy(unpaired = true) }
      else attachProblem(if (error == BoardError.TooLarge) "$label is over 10 MiB." else "Could not upload $label.")
    } catch (error: CancellationException) {
      throw error
    } catch (_: Exception) {
      attachProblem("Could not read that picture.")
    } catch (_: OutOfMemoryError) {
      attachProblem("Could not read that picture.")
    } finally {
      mutableState.update { it.copy(uploading = it.uploading - label) }
    }
  }

  fun detach(n: Int) {
    if (mutableState.value.sending) return
    mutableState.update {
      if (n !in 1..it.attached.size) it
      else it.copy(attached = it.attached.filterIndexed { at, _ -> at != n - 1 }, attachError = "")
    }
  }

  fun send() {
    viewModelScope.launch { answer() }
  }

  suspend fun load() {
    try {
      val detail = client.read("decision/$ref", DecisionDetail.serializer()).data
      val open = detail.decision.status == "open"
      if (!open) drafts.write(fleet, ref, "")
      mutableState.update {
        if (open) it.copy(detail = detail, failed = false, unpaired = false)
        else it.copy(detail = detail, failed = false, unpaired = false, picks = emptyList(), note = "", message = warned)
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (error == BoardError.Unpaired) it.copy(unpaired = true) else it.copy(failed = true)
      }
    }
  }

  suspend fun answer() {
    val now = mutableState.value
    val detail = now.detail ?: return
    if (now.sending || now.answered) return
    val multi = detail.decision.multi
    val chosen = now.chosen
    val pick = if (multi) null else chosen.firstOrNull()
    val note = now.note.trim()
    if (now.uploading.isNotEmpty()) {
      mutableState.update { it.copy(message = "Wait for the picture to upload.") }
      return
    }
    val files = now.attached.takeIf { now.pictures }.orEmpty()
    if (!now.ready) {
      val message =
        if (chosen.isEmpty() && detail.options.isNotEmpty()) "Pick an option or write an answer."
        else "Write your answer."
      mutableState.update { it.copy(message = message) }
      return
    }
    mutableState.update { it.copy(sending = true, message = null) }
    val body = buildJsonObject {
      if (multi) {
        put("choices", buildJsonArray { chosen.forEach { add(it.value) } })
      } else {
        put("choice", pick?.value.orEmpty())
      }
      put("note", note)
      if (files.isNotEmpty()) put("attachments", buildJsonArray { files.forEach { add(it.name) } })
    }
    try {
      val warn =
        when (val sent = client.write("decision/$ref/answer", body.toString(), DecisionDetail.serializer())) {
          is Write.Updated -> {
            mutableState.update { it.copy(detail = sent.envelope.data) }
            sent.envelope.warn
          }
          is Write.Accepted -> {
            load()
            sent.warn
          }
        }
      sentAnswer()
      sentWarning(warn)
    } catch (error: BoardError.AppliedUnread) {
      sentAnswer()
      load()
      sentWarning(error.warn)
    } catch (_: BoardError.Conflict) {
      load()
      mutableState.update {
        val status = it.detail?.decision?.status?.takeIf { status -> status != "open" }
        it.copy(message = if (status == null) "$ref is no longer open." else "$ref is already $status.")
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (error == BoardError.Unpaired) it.copy(unpaired = true) else it.copy(message = sendRefusal(ref, error))
      }
      if (error == BoardError.Lost || error == BoardError.TimedOut) load()
    } finally {
      mutableState.update { it.copy(sending = false) }
    }
  }

  private fun sentWarning(warn: String?) {
    warned = warn
    mutableState.update { it.copy(message = warn) }
    if (!warn.isNullOrEmpty()) onWarn(warn)
  }

  private fun sentAnswer() {
    drafts.write(fleet, ref, "")
    mutableState.update { it.copy(note = "", picks = emptyList(), attached = emptyList(), attachError = "") }
  }
}

const val ANSWER_PICTURES = "answer_attachments"
