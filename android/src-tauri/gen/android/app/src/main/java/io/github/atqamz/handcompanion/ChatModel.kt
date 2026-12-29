package io.github.atqamz.handcompanion

import android.content.SharedPreferences
import androidx.compose.ui.text.TextRange
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.add
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

@Serializable
data class TimelineEntry(
  val key: String = "",
  val role: String,
  val at: String = "",
  val text: String = "",
  val no: Int = 0,
  val ref: String = "",
  val model: String = "",
  val delivery: String = "",
  val delivered: String = "",
  val input: Long = 0,
  val queued: Boolean = false,
  val shots: List<Shot> = emptyList(),
  val wakes: List<TimelineEntry> = emptyList()
)

@Serializable
data class TimelineWorking(
  val ref: String,
  val since: String,
  val on: String = "",
  val from: String = "",
  val last: String = "",
  val input: Long = 0
)

@Serializable
data class TimelineData(
  val live: Boolean = false,
  val older: Int = 0,
  val note: String = "",
  val working: TimelineWorking? = null,
  val entries: List<TimelineEntry> = emptyList()
)

@Serializable
data class TimelineEvent(
  val snapshot: Boolean = false,
  val from: Int = 0,
  val to: Int = 0,
  val older: Int = 0,
  val live: Boolean = false,
  val note: String = "",
  val working: TimelineWorking? = null,
  val entries: List<TimelineEntry> = emptyList(),
  val drop: List<String> = emptyList()
)

const val REVEAL_MISSING = "That entry is no longer in the conversation view."
const val REVEAL_FAILED = "Older messages could not be read."
const val REVEAL_PAGES = 20
private const val REVEAL_PREFIX = 64

fun entryMatches(entry: TimelineEntry, ref: String, at: String) =
  when (ref.firstOrNull()) {
    'i' -> entry.input != 0L && "i${entry.input}" == ref
    'y' -> entry.role == "supervisor" && entry.at == at
    else -> false
  }

fun entryPick(candidates: List<ChatEntry>, text: String): ChatEntry? {
  if (candidates.size <= 1) return candidates.firstOrNull()
  val wanted = text.trim()
  if (wanted.isEmpty()) return null
  val held = candidates.filter { it.entry.text.trim().isNotEmpty() }
  return held.firstOrNull { it.entry.text.trim().take(REVEAL_PREFIX) == wanted.take(REVEAL_PREFIX) }
    ?: held.filter { wanted.startsWith(it.entry.text.trim()) }.maxByOrNull { it.entry.text.trim().length }
}

fun entryIdentity(entry: TimelineEntry): String =
  when {
    entry.input != 0L -> "i${entry.input}"
    entry.no != 0 -> "n${entry.no}"
    else -> "${entry.role}@${entry.at}@${entry.text}"
  }

data class ChatEntry(val key: String, val entry: TimelineEntry) {
  val identity: String = entryIdentity(entry)
}

data class ChatState(
  val page: List<ChatEntry> = emptyList(),
  val older: List<ChatEntry> = emptyList(),
  val before: Int = 0,
  val to: Int? = null,
  val live: Boolean = false,
  val note: String = "",
  val working: TimelineWorking? = null,
  val loading: Boolean = true,
  val failed: Boolean = false,
  val refused: String? = null,
  val unpaired: Boolean = false,
  val olderLoading: Boolean = false,
  val olderFailed: Boolean = false,
  val aboveBottom: Boolean = false,
  val newReplies: Int = 0,
  val draft: String = "",
  val selection: TextRange = TextRange.Zero,
  val attached: List<Attached> = emptyList(),
  val uploading: List<String> = emptyList(),
  val attachError: String = "",
  val draftNote: String = "",
  val sending: Boolean = false,
  val sendError: String = "",
  val sendNote: String = "",
  val now: Long = 0,
  val history: Boolean = false,
  val focus: String? = null,
  val jump: Jump? = null,
  val revealMissing: Boolean = false,
  val revealFailed: Boolean = false
)

class Jump {
  var done = false
}

enum class ChatBody {
  Loading,
  Failed,
  Refused,
  Content
}

fun chatBody(state: ChatState) =
  when {
    state.refused != null -> ChatBody.Refused
    state.page.isNotEmpty() || state.older.isNotEmpty() -> ChatBody.Content
    state.loading -> ChatBody.Loading
    state.failed -> ChatBody.Failed
    else -> ChatBody.Content
  }

fun pageKeys(entries: List<TimelineEntry>): List<ChatEntry> {
  val keys = arrayOfNulls<String>(entries.size)
  val seen = HashMap<String, Int>()
  for (index in entries.indices.reversed()) {
    val entry = entries[index]
    val base = if (entry.input != 0L) "i${entry.input}" else "${entry.role}@${entry.at}"
    val count = (seen[base] ?: 0) + 1
    seen[base] = count
    keys[index] = if (count == 1) base else "$base#$count"
  }
  return entries.mapIndexed { index, entry -> ChatEntry(keys[index].orEmpty(), entry) }
}

fun mergeEntries(held: List<ChatEntry>, added: List<ChatEntry>): List<ChatEntry> {
  val out = held.toMutableList()
  for (entry in added) {
    val at = out.indexOfFirst { it.key == entry.key }
    if (at >= 0) {
      out[at] = entry
      continue
    }
    val when_ = epoch(entry.entry.at) ?: Long.MAX_VALUE
    val index = out.indexOfFirst { (epoch(it.entry.at) ?: 0L) < when_ }
    if (index < 0) out.add(entry) else out.add(index, entry)
  }
  return out
}

fun displayEntries(page: List<ChatEntry>, older: List<ChatEntry>) = page + older

fun chatDayKey(iso: String, zone: TimeZone): String {
  val at = epoch(iso) ?: return iso
  return SimpleDateFormat("yyyy-MM-dd", Locale.ROOT).apply { timeZone = zone }.format(Date(at))
}

fun chatDay(iso: String, zone: TimeZone): String {
  val at = epoch(iso) ?: return iso
  return SimpleDateFormat("EEE d MMM", Locale.ENGLISH).apply { timeZone = zone }.format(Date(at))
}

fun chatClock(iso: String, zone: TimeZone): String {
  val at = epoch(iso) ?: return iso
  return SimpleDateFormat("HH:mm", Locale.ROOT).apply { timeZone = zone }.format(Date(at))
}

fun deliveryWords(entry: TimelineEntry, zone: TimeZone = TimeZone.getDefault()): String =
  when {
    entry.queued || entry.delivery == "queued" -> "queued"
    entry.delivery.isNotEmpty() && entry.delivered.isNotEmpty() ->
      "${entry.delivery} ${chatClock(entry.delivered, zone)}"
    entry.delivery.isNotEmpty() -> entry.delivery
    else -> ""
  }

sealed interface ChatRow {
  val key: String

  data class Day(override val key: String, val label: String) : ChatRow

  data class Hand(override val key: String, val entry: ChatEntry) : ChatRow

  data class Wakes(override val key: String, val entry: ChatEntry) : ChatRow

  data class Message(override val key: String, val entry: ChatEntry, val mine: Boolean) : ChatRow
}

fun chatRows(entries: List<ChatEntry>, zone: TimeZone = TimeZone.getDefault()): List<ChatRow> {
  val rows = ArrayList<ChatRow>(entries.size + 2)
  for (index in entries.indices) {
    val entry = entries[index]
    rows +=
      when (entry.entry.role) {
        "hand" -> ChatRow.Hand(entry.key, entry)
        "wakes" -> ChatRow.Wakes(entry.key, entry)
        "operator" -> ChatRow.Message(entry.key, entry, true)
        else -> ChatRow.Message(entry.key, entry, false)
      }
    val next = entries.getOrNull(index + 1) ?: continue
    if (chatDayKey(entry.entry.at, zone) != chatDayKey(next.entry.at, zone)) {
      rows += ChatRow.Day("day:${entry.key}", chatDay(entry.entry.at, zone))
    }
  }
  return rows
}

private val EVENT_KIND = Regex("\\b(attempt|decision|report|supervisor|task|timer)\\.([a-z]+)")
private val REF_COLON = Regex("\\b([adprst][0-9]+):\\s*(;|$)")

fun handWords(text: String): String {
  val plain = text.removePrefix("wake: ")
  val named =
    EVENT_KIND.replace(plain) { "${it.groupValues[1]} ${it.groupValues[2]}" }
  return REF_COLON.replace(named) { it.groupValues[1] + it.groupValues[2] }.trim()
}

fun wakesSpan(wakes: List<TimelineEntry>, zone: TimeZone = TimeZone.getDefault()): String {
  val first = wakes.firstOrNull()?.let { chatClock(it.at, zone) }.orEmpty()
  val last = wakes.lastOrNull()?.let { chatClock(it.at, zone) }.orEmpty()
  return "$first–$last"
}

fun wakesWords(wakes: List<TimelineEntry>, zone: TimeZone = TimeZone.getDefault()) =
  "${wakes.size} wakes ${wakesSpan(wakes, zone)}"

fun agoWords(from: Long, now: Long): String {
  val seconds = ((now - from).coerceAtLeast(0) / 1_000).toInt()
  return when {
    seconds < 60 -> "${seconds}s"
    seconds < 3_600 -> "${seconds / 60}m"
    else -> "${seconds / 3_600}h ${(seconds % 3_600) / 60}m"
  }
}

fun elapsedWords(from: Long, now: Long): String {
  val minutes = ((now - from).coerceAtLeast(0) / 60_000).toInt()
  return when {
    minutes < 1 -> "<1m"
    minutes < 60 -> "${minutes}m"
    else -> "${minutes / 60}h ${minutes % 60}m"
  }
}

fun workingWords(
  working: TimelineWorking,
  now: Long,
  zone: TimeZone = TimeZone.getDefault()
): String {
  val out = StringBuilder("${working.ref} working")
  epoch(working.since)?.let { out.append(" · ").append(elapsedWords(it, now)) }
  epoch(working.last)?.let {
    out.append(" · last output ").append(agoWords(it, now)).append(" ago")
  }
  out.append(" · ")
  if (working.input != 0L && working.from.isNotEmpty()) {
    out.append("on your ").append(chatClock(working.from, zone)).append(" message")
  } else {
    out.append(working.on.ifEmpty { "since the turn began" })
  }
  return out.toString()
}

fun aboveBottom(firstIndex: Int, offset: Int, threshold: Int) =
  firstIndex != 0 || offset > threshold

fun pinned(firstIndex: Int, offset: Int, threshold: Int) =
  !aboveBottom(firstIndex, offset, threshold)

fun keyboardShown(imeBottom: Int, navBottom: Int) = imeBottom > navBottom

fun composerMaxDp(screenDp: Int, imeDp: Int, floor: Int = 44) =
  maxOf(floor, (screenDp - imeDp) * 2 / 5)

fun tabsVisible(tab: Tab?, keyboard: Boolean) = !(keyboard && (tab ?: Tab.Tasks) == Tab.Chat)

fun latestCount(current: Int, above: Boolean, added: List<TimelineEntry>) =
  if (!above) 0 else current + added.count { it.role == "supervisor" }

const val UNSURE_SENT = "Not sure the message was sent."

data class UnsureSend(val text: String, val after: Long)

private sealed interface Arrival {
  data class Found(val entry: TimelineEntry) : Arrival

  data object Absent : Arrival

  data object Unread : Arrival
}

private fun continues(draft: String, sent: String) = draft.startsWith("$sent\n")

private fun sameMessage(entry: String, sent: String) =
  entry.replace("\r\n", "\n").trim() == sent.replace("\r\n", "\n").trim()

const val DRAFT_MILLIS = 300L
const val DRAFT_TTL_MILLIS = 30L * 24 * 60 * 60 * 1000

interface ComposerDrafts {
  fun read(fleet: String, now: Long): String

  fun write(fleet: String, text: String, now: Long)

  fun readUnsure(fleet: String): UnsureSend?

  fun writeUnsure(fleet: String, sent: UnsureSend?)

  fun readFiles(fleet: String, now: Long): List<Attached>

  fun writeFiles(fleet: String, files: List<Attached>, now: Long)
}

fun filesKey(fleet: String) = "$fleet!files"

fun encodeFiles(files: List<Attached>, now: Long) =
  "$now\n" + boardJson.encodeToString(ListSerializer(Attached.serializer()), files)

fun decodeFiles(raw: String, now: Long, ttl: Long): List<Attached> {
  if ('\n' !in raw) return emptyList()
  val at = raw.substringBefore('\n').toLongOrNull() ?: return emptyList()
  if (now - at >= ttl) return emptyList()
  return try {
    boardJson.decodeFromString(ListSerializer(Attached.serializer()), raw.substringAfter('\n'))
  } catch (_: Exception) {
    emptyList()
  }
}

fun unsureKey(fleet: String) = "$fleet!unsure"

fun encodeUnsure(sent: UnsureSend) = "${sent.after}\n${sent.text}"

fun decodeUnsure(raw: String): UnsureSend? {
  if ('\n' !in raw) return null
  val after = raw.substringBefore('\n').toLongOrNull() ?: return null
  return UnsureSend(raw.substringAfter('\n'), after)
}

fun draftKey(fleet: String, at: Long) = "$fleet@$at"

fun draftSavedAt(key: String, fleet: String): Long? {
  val prefix = "$fleet@"
  if (!key.startsWith(prefix)) return null
  return key.removePrefix(prefix).toLongOrNull()
}

fun clearFleetDrafts(prefs: SharedPreferences, fleets: Collection<String>) {
  if (fleets.isEmpty()) return
  val owned = prefs.all.keys.filter { key -> fleets.any { key.startsWith("$it@") || key.startsWith("$it!") || key.startsWith("$it/") } }
  if (owned.isEmpty()) return
  prefs.edit().apply { owned.forEach { remove(it) } }.apply()
}

fun fleetDraftKeys(all: Map<String, Any?>, fleet: String): List<String> =
  all.keys.filter { draftSavedAt(it, fleet) != null }

fun liveDraft(all: Map<String, Any?>, fleet: String, now: Long, ttl: Long): String {
  val newest =
    all.entries
      .mapNotNull { (key, value) -> draftSavedAt(key, fleet)?.let { at -> at to (value as? String) } }
      .filter { it.second != null }
      .maxByOrNull { it.first } ?: return ""
  if (now - newest.first >= ttl) return ""
  return newest.second.orEmpty()
}

class PrefsComposerDrafts(
  private val prefs: SharedPreferences,
  private val ttl: Long = DRAFT_TTL_MILLIS
) : ComposerDrafts {
  override fun read(fleet: String, now: Long): String {
    val all = prefs.all
    val held = liveDraft(all, fleet, now, ttl)
    val keys = fleetDraftKeys(all, fleet)
    if (held.isEmpty() && keys.isNotEmpty()) {
      prefs.edit().apply {
        keys.forEach { remove(it) }
        remove(unsureKey(fleet))
      }.apply()
    }
    return held
  }

  override fun readUnsure(fleet: String): UnsureSend? {
    return decodeUnsure(prefs.getString(unsureKey(fleet), null) ?: return null)
  }

  override fun writeUnsure(fleet: String, sent: UnsureSend?) {
    prefs.edit().apply {
      if (sent == null) remove(unsureKey(fleet))
      else putString(unsureKey(fleet), encodeUnsure(sent))
    }.apply()
  }

  override fun readFiles(fleet: String, now: Long): List<Attached> =
    decodeFiles(prefs.getString(filesKey(fleet), null) ?: return emptyList(), now, ttl)

  override fun writeFiles(fleet: String, files: List<Attached>, now: Long) {
    prefs.edit().apply {
      if (files.isEmpty()) remove(filesKey(fleet)) else putString(filesKey(fleet), encodeFiles(files, now))
    }.apply()
  }

  override fun write(fleet: String, text: String, now: Long) {
    val keys = fleetDraftKeys(prefs.all, fleet)
    prefs.edit().apply {
      keys.forEach { remove(it) }
      if (text.isNotEmpty()) putString(draftKey(fleet, now), text) else remove(unsureKey(fleet))
    }.apply()
  }
}

class ChatModel(
  private val fleet: String,
  transport: Transport,
  private val drafts: ComposerDrafts,
  private val bus: LiveBus = LiveBus.shared,
  private val pollMillis: Long = POLL_MILLIS,
  private val nowMillis: () -> Long = { System.currentTimeMillis() },
  private val draftMillis: Long = DRAFT_MILLIS,
  private val io: CoroutineDispatcher = Dispatchers.IO,
  uploads: Uploads = CoreUploads
) : ViewModel() {
  private val mutableState = MutableStateFlow(ChatState(now = nowMillis()))
  val state: StateFlow<ChatState> = mutableState

  private val client = BoardClient(fleet, transport, io, uploads)
  private val uploadLock = Mutex()
  private val lock = Mutex()
  private val olderLock = Mutex()
  private val edits = Channel<Unit>(Channel.CONFLATED)
  @Volatile private var cursor: String? = null
  @Volatile private var supported: Boolean? = null
  @Volatile private var pending = false
  @Volatile private var unsure: UnsureSend? = null

  suspend fun run() {
    pending = false
    restoreDraft()
    try {
      val since = bus.stream(fleet)
      load()
      if (ended()) return
      val supported = eventsSupported()
      if (mutableState.value.unpaired) return
      coroutineScope {
        launch { tick() }
        launch { saveDrafts() }
        if (!supported) {
          poll()
        } else {
          launch { bus.recover(fleet, since, pollMillis, ::ended, ::load) }
          bus.events.filter { it.fleet == fleet }.collect(::reduce)
        }
      }
    } finally {
      flushDraft()
    }
  }

  fun restoreDraft() {
    val held = drafts.read(fleet, nowMillis())
    val files = drafts.readFiles(fleet, nowMillis())
    if (held.isEmpty() && files.isEmpty()) return
    val restored =
      drafts.readUnsure(fleet)?.takeIf { it.text == held || continues(held, it.text) }
    mutableState.update {
      if (it.draft.isNotEmpty() || it.attached.isNotEmpty()) it
      else {
        unsure = restored
        it.copy(
          draft = held,
          selection = TextRange(held.length),
          attached = files,
          draftNote = "Draft restored",
          sendError = if (restored == null) it.sendError else UNSURE_SENT
        )
      }
    }
  }

  fun edit(text: String, selection: TextRange = TextRange(text.length)) {
    unsure?.let {
      val kept = continues(mutableState.value.draft, it.text) && continues(text, it.text)
      if (it.text != text && !kept) holdUnsure(null)
    }
    mutableState.update {
      it.copy(draft = text, selection = selection, sendError = "", sendNote = "", attachError = "")
    }
    edits.trySend(Unit)
  }

  fun append(line: String) {
    restoreDraft()
    val draft = mutableState.value.draft
    val held = unsure?.takeIf { it.text == draft || continues(draft, it.text) }
    edit(if (held == null) withLine(draft, line) else "$draft\n$line")
    if (held == null) return
    holdUnsure(held)
    if (!mutableState.value.sending) mutableState.update { it.copy(sendError = UNSURE_SENT) }
  }

  fun attach(picks: List<Pick>) {
    viewModelScope.launch { attachNow(picks) }
  }

  fun attachProblem(message: String) = mutableState.update { it.copy(attachError = message) }

  fun receive(text: String, picks: List<Pick>) {
    if (mutableState.value.sending) {
      attachProblem("A message is sending. Share again when it has gone.")
      return
    }
    restoreDraft()
    val shared = text.trim()
    if (shared.isNotEmpty()) {
      val now = mutableState.value
      val joined = if (now.draft.isBlank()) shared else now.draft.trimEnd() + "\n" + shared
      edit(joined)
    }
    attach(picks)
  }

  suspend fun attachNow(picks: List<Pick>) {
    uploadLock.withLock { picks.forEach { attachOne(it) } }
  }

  private suspend fun attachOne(pick: Pick) {
    if (mutableState.value.sending) return
    val picked =
      try {
        withContext(io) { pick() }
      } catch (error: CancellationException) {
        throw error
      } catch (_: Exception) {
        mutableState.update { it.copy(attachError = "Could not read that file.") }
        return
      }
    val label = picked.name
    if (mutableState.value.attached.size >= MAX_ATTACHED) {
      mutableState.update { it.copy(attachError = "At most $MAX_ATTACHED files in one message.") }
      return
    }
    if (picked.size > MAX_UPLOAD_BYTES) {
      mutableState.update { it.copy(attachError = tooBig(label)) }
      return
    }
    mutableState.update { it.copy(uploading = it.uploading + label, attachError = "") }
    try {
      val bytes = withContext(io) { picked.read() }
      if (bytes.size > MAX_UPLOAD_BYTES) {
        mutableState.update { it.copy(attachError = tooBig(label)) }
        return
      }
      val file = client.upload(label, bytes)
      if (unsure?.let { continues(mutableState.value.draft, it.text) } == true) holdUnsure(null)
      mutableState.update {
        val field = insertToken(Field(it.draft, it.selection), it.attached.size + 1)
        it.copy(
          attached = it.attached + file,
          draft = field.text,
          selection = field.selection,
          sendError = "",
          sendNote = ""
        )
      }
      drafts.writeFiles(fleet, mutableState.value.attached, nowMillis())
      edits.trySend(Unit)
    } catch (error: BoardError) {
      if (error == BoardError.Unpaired) mutableState.update { it.copy(unpaired = true) }
      else mutableState.update { it.copy(attachError = attachWords(label, error)) }
    } catch (error: CancellationException) {
      throw error
    } catch (_: Exception) {
      mutableState.update { it.copy(attachError = "Could not read that file.") }
    } catch (_: OutOfMemoryError) {
      mutableState.update { it.copy(attachError = "Could not read that picture.") }
    } finally {
      mutableState.update { it.copy(uploading = it.uploading - label) }
    }
  }

  fun detach(n: Int) {
    val state = mutableState.value
    if (state.sending || n !in 1..state.attached.size) return
    mutableState.update {
      if (n !in 1..it.attached.size) it
      else {
        val field = dropToken(Field(it.draft, it.selection), n, it.attached.size)
        it.copy(
          attached = it.attached.filterIndexed { index, _ -> index != n - 1 },
          draft = field.text,
          selection = field.selection,
          attachError = ""
        )
      }
    }
    drafts.writeFiles(fleet, mutableState.value.attached, nowMillis())
    edits.trySend(Unit)
  }

  private fun tooBig(name: String) = "$name is over 10 MiB."

  private fun attachWords(name: String, error: BoardError): String =
    when {
      error == BoardError.TooLarge || (error is BoardError.Other && error.status == 413) ->
        tooBig(name)
      error == BoardError.Lost || error == BoardError.TimedOut -> "Could not upload $name."
      else -> sendWords(error).takeIf { it != UNSURE_SENT } ?: "Could not upload $name."
    }

  private fun holdUnsure(sent: UnsureSend?) {
    unsure = sent
    drafts.writeUnsure(fleet, sent)
  }

  fun flushDraft() {
    val text = mutableState.value.draft
    drafts.write(fleet, text, nowMillis())
    noteSaved(text)
  }

  private fun noteSaved(text: String) {
    val at = nowMillis()
    mutableState.update {
      if (it.draft != text) it
      else it.copy(draftNote = if (text.isEmpty()) "" else "Draft saved " + hhmm(Date(at)))
    }
  }

  private fun saveDraft() {
    val text = mutableState.value.draft
    drafts.write(fleet, text, nowMillis())
    noteSaved(text)
  }

  private suspend fun saveDrafts() {
    while (true) {
      edits.receive()
      while (withTimeoutOrNull(draftMillis) { edits.receive() } != null) {}
      saveDraft()
    }
  }

  fun send() {
    if (mutableState.value.sending) return
    viewModelScope.launch { sendNow() }
  }

  suspend fun sendNow() {
    val state = mutableState.value
    if (state.sending || state.uploading.isNotEmpty()) return
    if (state.draft.isBlank() && state.attached.isEmpty()) return
    val text = state.draft
    val files = state.attached.map { it.name }
    mutableState.update { it.copy(sending = true, sendError = "", sendNote = "") }
    flushDraft()
    try {
      val prior = unsure?.takeIf { it.text == text || continues(text, it.text) }
      if (prior != null) {
        when (val found = landed(prior.text, prior.after)) {
          is Arrival.Found -> {
            holdUnsure(null)
            if (accepted(prior.text)) {
              val words = deliveryWords(found.entry)
              mutableState.update {
                it.copy(sendNote = if (words.isEmpty()) "Already sent" else "Already sent, $words")
              }
            }
            return
          }
          Arrival.Unread -> {
            mutableState.update { it.copy(sendError = UNSURE_SENT) }
            return
          }
          Arrival.Absent -> holdUnsure(null)
        }
      }
      val after = lastInput()
      val body =
        buildJsonObject {
            put("text", text)
            if (files.isNotEmpty()) put("attachments", buildJsonArray { files.forEach { add(it) } })
          }
          .toString()
      try {
        when (val sent = client.write("message", body, TimelineData.serializer())) {
          is Write.Updated -> {
            cursor = sent.envelope.cursor
            fill(sent.envelope.data)
          }
          is Write.Accepted -> reread()
        }
        accepted(text)
      } catch (_: BoardError.AppliedUnread) {
        accepted(text)
        reread()
      } catch (error: BoardError) {
        when {
          error == BoardError.Unpaired ->
            mutableState.update { it.copy(unpaired = true, sending = false) }
          error == BoardError.Lost || error == BoardError.TimedOut -> {
            holdUnsure(UnsureSend(text, after))
            if (landed(text, after) is Arrival.Found) {
              holdUnsure(null)
              accepted(text)
            } else {
              mutableState.update { it.copy(sendError = sendWords(error)) }
            }
          }
          else -> mutableState.update { it.copy(sendError = sendWords(error)) }
        }
      }
    } finally {
      mutableState.update { it.copy(sending = false) }
    }
  }

  private fun lastInput(): Long =
    displayEntries(mutableState.value.page, mutableState.value.older)
      .filter { it.entry.role == "operator" }
      .maxOfOrNull { it.entry.input } ?: 0L

  private suspend fun landed(text: String, after: Long): Arrival =
    try {
      val read = client.read("timeline", TimelineData.serializer())
      cursor = read.cursor
      fill(read.data)
      read.data.entries
        .firstOrNull { it.role == "operator" && it.input > after && sameMessage(it.text, text) }
        ?.let { Arrival.Found(it) } ?: Arrival.Absent
    } catch (error: BoardError) {
      if (error == BoardError.Unpaired) mutableState.update { it.copy(unpaired = true) }
      Arrival.Unread
    }

  private fun accepted(sent: String): Boolean {
    val held = mutableState.value.draft
    val gone = held == sent || continues(held, sent)
    val rest =
      when {
        held == sent -> ""
        gone -> held.substring(sent.length + 1)
        else -> held
      }
    drafts.writeFiles(fleet, emptyList(), nowMillis())
    drafts.write(fleet, rest, nowMillis())
    mutableState.update {
      if (gone && it.draft == held) {
        it.copy(
          draft = rest,
          selection = TextRange(rest.length),
          attached = emptyList(),
          draftNote = "",
          sending = false
        )
      } else {
        it.copy(attached = emptyList(), sending = false)
      }
    }
    return gone
  }

  suspend fun poll(): Nothing {
    while (true) {
      delay(pollMillis)
      load()
    }
  }

  private fun ended() = mutableState.value.unpaired || mutableState.value.refused != null

  private suspend fun tick() {
    while (true) {
      delay(1_000)
      if (mutableState.value.working != null) mutableState.update { it.copy(now = nowMillis()) }
    }
  }

  private suspend fun eventsSupported(): Boolean {
    if (supported == true) return true
    val features =
      try {
        client.features()
      } catch (error: BoardError) {
        if (error != BoardError.Unpaired) return true
        mutableState.update { it.copy(unpaired = true, loading = false) }
        return false
      }
    if ("history" in features) mutableState.update { it.copy(history = true) }
    val events = "events" in features
    if (events) supported = true
    return events
  }

  suspend fun load() {
    do {
      pending = false
      lock.withLock {
        try {
          readAfter(cursor)
        } catch (_: BoardError.BadCursor) {
          cursor = null
          try {
            readAfter(null)
          } catch (error: BoardError) {
            failed(error)
          }
        } catch (error: BoardError) {
          failed(error)
        }
      }
    } while (pending)
  }

  private suspend fun readAfter(from: String?) {
    val shown = mutableState.value.page
    val poll = client.readSince("timeline", from, TimelineData.serializer())
    if (mutableState.value.page === shown) apply(poll)
  }

  private fun apply(poll: Poll<TimelineData>) {
    when (poll) {
      is Poll.Changed -> {
        cursor = poll.envelope.cursor
        fill(poll.envelope.data)
      }
      Poll.Unchanged -> mutableState.update { it.copy(loading = false, failed = false) }
    }
  }

  private fun fill(data: TimelineData) {
    val page = pageKeys(data.entries)
    val fetched = page.mapTo(HashSet()) { it.identity }
    mutableState.update { state ->
      val older = state.older.filterNot { it.identity in fetched }
      val known = state.page.mapTo(HashSet()) { it.identity }
      val added = data.entries.filter { it.role == "supervisor" && entryIdentity(it) !in known }
      state.copy(
        page = page,
        older = older,
        before = if (older.isEmpty()) data.older else state.before,
        to = data.older + data.entries.size,
        live = data.live,
        note = data.note,
        working = data.working,
        loading = false,
        failed = false,
        refused = null,
        unpaired = false,
        olderFailed = false,
        newReplies = latestCount(state.newReplies, state.aboveBottom, added),
        now = nowMillis()
      )
    }
  }

  private fun failed(error: BoardError) {
    if (error == BoardError.Unpaired) {
      mutableState.update {
        it.copy(unpaired = true, loading = false, failed = false, olderLoading = false)
      }
      return
    }
    if (error is BoardError.Forbidden) {
      mutableState.update {
        it.copy(
          loading = false,
          failed = false,
          refused = error.message?.takeIf(String::isNotBlank) ?: "The Board refused the Chat.",
          olderLoading = false
        )
      }
      return
    }
    mutableState.update {
      it.copy(
        loading = false,
        failed = it.page.isEmpty() && it.older.isEmpty(),
        olderLoading = false
      )
    }
  }

  internal suspend fun reduce(event: LiveEvent) {
    when (event.topic) {
      "timeline" -> timeline(event)
      "resync" -> if ("timeline" in topics(event.json)) refreshHint()
      "touched" -> if ("timeline" in topics(event.json)) refreshHint()
    }
  }

  private suspend fun timeline(event: LiveEvent) {
    val data =
      try {
        boardJson.decodeFromString<TimelineEvent>(event.json)
      } catch (_: Exception) {
        return
      }
    val held = mutableState.value.to
    if (held != null) {
      if (data.to < held) {
        if (!data.snapshot) applyInPlace(data)
        return
      }
      if (data.to == held && !data.snapshot && data.from != held) return
    }
    if (data.snapshot) {
      replace(data)
      return
    }
    if (held == null) {
      reread()
      return
    }
    if (event.gap || data.from != held) {
      reread()
      return
    }
    delta(data)
  }

  private fun applyInPlace(data: TimelineEvent) {
    mutableState.update { state ->
      val held = state.page.mapTo(HashSet()) { it.key }
      if (data.entries.isEmpty() ||
        data.entries.any { it.key.isEmpty() || it.key !in held }
      ) {
        state
      } else {
        state.copy(
          page = mergeEntries(state.page, data.entries.map { ChatEntry(it.key, it) }),
          now = nowMillis()
        )
      }
    }
  }

  private suspend fun reread() {
    cursor = null
    if (lock.isLocked) pending = true else load()
  }

  private fun eventEntries(entries: List<TimelineEntry>) =
    if (entries.all { it.key.isNotEmpty() }) entries.map { ChatEntry(it.key, it) }
    else pageKeys(entries)

  private fun replace(data: TimelineEvent) {
    val page = eventEntries(data.entries)
    val held = page.mapTo(HashSet()) { it.identity }
    mutableState.update { state ->
      val older = state.older.filterNot { it.identity in held }
      val known = state.page.mapTo(HashSet()) { it.identity }
      val added = data.entries.filter { it.role == "supervisor" && entryIdentity(it) !in known }
      state.copy(
        page = page,
        older = older,
        before = if (older.isEmpty()) data.older else state.before,
        to = data.to,
        live = data.live,
        note = data.note,
        working = data.working,
        loading = false,
        failed = false,
        refused = null,
        unpaired = false,
        olderFailed = false,
        newReplies = latestCount(state.newReplies, state.aboveBottom, added),
        now = nowMillis()
      )
    }
  }

  private fun delta(data: TimelineEvent) {
    mutableState.update { state ->
      val held = state.page.mapTo(HashSet()) { it.identity }
      val added = data.entries.filter { it.role == "supervisor" && entryIdentity(it) !in held }
      val page =
        mergeEntries(state.page, eventEntries(data.entries)).filterNot { it.key in data.drop }
      state.copy(
        page = page,
        before = if (state.older.isEmpty()) data.older else state.before,
        to = data.to,
        live = data.live,
        note = data.note,
        working = data.working,
        loading = false,
        failed = false,
        refused = null,
        unpaired = false,
        newReplies = latestCount(state.newReplies, state.aboveBottom, added),
        now = nowMillis()
      )
    }
  }

  fun scrolled(above: Boolean) {
    mutableState.update {
      if (above) {
        if (it.aboveBottom) it else it.copy(aboveBottom = true)
      } else {
        if (!it.aboveBottom && it.newReplies == 0 && it.focus == null) it
        else it.copy(aboveBottom = false, newReplies = 0, focus = null)
      }
    }
  }

  fun retry() {
    if (!lock.isLocked) viewModelScope.launch { load() }
  }

  fun loadOlder() {
    viewModelScope.launch { older() }
  }

  suspend fun older() =
    olderLock.withLock {
      val state = mutableState.value
      if (state.before <= 0 || state.olderLoading) return@withLock
      val before = state.before
      mutableState.update { it.copy(olderLoading = true, olderFailed = false) }
      try {
        val data = client.read("timeline?before=$before", TimelineData.serializer()).data
        val fetched =
          pageKeys(data.entries).map { it.copy(key = "b$before/${it.key}") }
        mutableState.update { held ->
          val known = displayEntries(held.page, held.older).mapTo(HashSet()) { it.identity }
          held.copy(
            older = held.older + fetched.filterNot { it.identity in known },
            before = data.older,
            olderLoading = false,
            olderFailed = false,
            unpaired = false
          )
        }
      } catch (error: BoardError) {
        if (error == BoardError.Unpaired) {
          mutableState.update { it.copy(unpaired = true, olderLoading = false) }
        } else {
          mutableState.update {
            it.copy(olderLoading = false, olderFailed = it.page.isNotEmpty() || it.older.isNotEmpty())
          }
        }
      }
    }

  private var revealTarget: Triple<String, String, String>? = null

  fun reveal(ref: String, at: String, text: String = "") {
    revealTarget = Triple(ref, at, text)
    viewModelScope.launch { revealNow(ref, at, text) }
  }

  fun retryReveal() {
    val target = revealTarget ?: return
    viewModelScope.launch { revealNow(target.first, target.second, target.third) }
  }

  suspend fun revealNow(ref: String, at: String, text: String = "") {
    mutableState.update { it.copy(focus = null, revealMissing = false, revealFailed = false) }
    mutableState.first { !it.loading }
    var pages = 0
    while (true) {
      val held = mutableState.value
      val found =
        entryPick(displayEntries(held.page, held.older).filter { entryMatches(it.entry, ref, at) }, text)
      if (found != null) {
        mutableState.update { it.copy(focus = found.key, jump = Jump()) }
        return
      }
      val before = held.before
      if (before <= 0 || pages >= REVEAL_PAGES) break
      older()
      pages++
      if (mutableState.value.before == before) {
        mutableState.update { it.copy(revealFailed = true) }
        return
      }
    }
    mutableState.update { it.copy(revealMissing = true) }
  }

  fun retryOlder() {
    if (!olderLock.isLocked) loadOlder()
  }

  private suspend fun refreshHint() {
    if (lock.isLocked) {
      pending = true
      return
    }
    load()
  }

  private fun sendWords(error: BoardError): String =
    when (error) {
      BoardError.Lost,
      BoardError.TimedOut -> UNSURE_SENT
      BoardError.Busy -> "Your host is busy. Try again."
      BoardError.Unreachable,
      BoardError.NoHost -> "Your host is not reachable."
      BoardError.BoardNotRunning -> "The Board is not running."
      is BoardError.Forbidden -> error.message?.takeIf(String::isNotBlank) ?: CONTROLS_OFF
      else -> error.message?.takeIf(String::isNotBlank) ?: "Could not send the message."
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
}
