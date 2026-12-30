package io.github.atqamz.handcompanion

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicBoolean
import java.text.ParseException
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject

const val POLL_MILLIS = 5_000L

data class Badge(val text: String, val tone: Tone)

data class FleetRow(
  val id: String,
  val name: String = id,
  val badge: Badge? = null,
  val open: Int = 0,
  val clear: Boolean = false,
  val since: String? = null,
  val pill: Badge? = null,
  val seen: String? = null,
  val paired: Boolean = true,
  val unreadable: Boolean = false,
  val stale: Boolean = false
)

data class Band(
  val title: String,
  val body: String? = null,
  val retry: Boolean = true,
  val live: Boolean = false
)

data class HostGroup(
  val endpoint: String,
  val id: String,
  val name: String,
  val rows: List<FleetRow> = emptyList(),
  val band: Band? = null
) {
  val unpaired get() = rows.isNotEmpty() && rows.none(FleetRow::paired)

  val stale get() = band?.retry == true
}

data class Forgetting(val endpoint: String?, val name: String?, val fleets: Int)

data class SignOutMiss(val id: String, val name: String, val reason: String)

sealed interface SignOutResult {
  object Done : SignOutResult

  object NotCleared : SignOutResult

  data class Failed(val fleets: List<SignOutMiss>) : SignOutResult
}

data class SignOutFailure(val sentence: String, val retry: Boolean)

fun signOutResult(text: String?): SignOutResult {
  val root = parse(text)
  return when (root.field("outcome")) {
    "done" -> SignOutResult.Done
    "failed" ->
      SignOutResult.Failed(
        (root["fleets"] as? JsonArray)
          ?.mapNotNull { item ->
            val fleet = item as? JsonObject ?: return@mapNotNull null
            SignOutMiss(
              fleet.field("id") ?: return@mapNotNull null,
              fleet.field("name").orEmpty(),
              fleet.field("reason").orEmpty()
            )
          }
          .orEmpty()
      )
    else -> SignOutResult.NotCleared
  }
}

const val SIGN_OUT_TOO_OLD =
  "This host is too old to sign out. Update it, or Forget only and revoke this Companion on the Companion page in the Hand window on the host."

fun signOutFailure(host: String, result: SignOutResult): SignOutFailure {
  val misses = (result as? SignOutResult.Failed)?.fleets.orEmpty()
  val silent = misses.filter { it.reason == "unreachable" }
  return when {
    silent.isNotEmpty() ->
      SignOutFailure(
        "$host did not answer for ${silent.joinToString(", ") { it.name.ifBlank { it.id } }}. " +
          "This Companion is still paired there. Try again, or Forget only and revoke it on " +
          "the Companion page in the Hand window on the host.",
        true
      )
    misses.any { it.reason == "too_old" } -> SignOutFailure(SIGN_OUT_TOO_OLD, false)
    misses.any { it.reason == "not_recognised" } ->
      SignOutFailure("$host no longer recognises this Companion. Forget only, then revoke it on the Companion page in the Hand window on the host.", false)
    else -> SignOutFailure(FORGET_FAILED, true)
  }
}

data class FleetsState(
  val hosts: List<HostGroup> = emptyList(),
  val band: Band? = null,
  val alertsOff: Boolean = false,
  val asking: Forgetting? = null,
  val signing: Boolean = false,
  val failure: SignOutFailure? = null,
  val notice: String? = null,
  val loaded: Boolean = false,
  val phone: PhoneInfo? = null,
  val appLatest: String? = null,
  val checks: AlertChecks? = null
) {
  val rows get() = hosts.flatMap(HostGroup::rows)

  fun hostOf(fleet: String) = hosts.firstOrNull { host -> host.rows.any { it.id == fleet } }
}

enum class FleetsBody {
  Loading,
  Rows
}

fun fleetsBody(state: FleetsState) =
  if (state.loaded) FleetsBody.Rows else FleetsBody.Loading

const val FORGET_FAILED = "Can't clear the saved login. Try again."

fun hhmm(date: Date) = SimpleDateFormat("HH:mm", Locale.getDefault()).format(date)

fun localTime(iso: String): String? = epoch(iso)?.let { hhmm(Date(it)) }

fun localDay(iso: String): String? = epoch(iso)?.let { SimpleDateFormat("d MMM HH:mm", Locale.ENGLISH).format(Date(it)) }

fun epoch(iso: String?): Long? =
  try {
    iso?.let {
      SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssXXX", Locale.ROOT)
        .parse(it.replace(Regex("\\.\\d+"), ""))
        ?.time
    }
  } catch (_: ParseException) {
    null
  }

fun toneOf(name: String?) =
  when (name) {
    "fail" -> Tone.Fail
    "wait" -> Tone.Wait
    "pass" -> Tone.Pass
    "accent",
    "link" -> Tone.Accent
    else -> Tone.Neutral
  }

fun pill(status: Status) =
  Badge(
    status.line,
    when (status.pill) {
      "working" -> Tone.Accent
      "ready" -> Tone.Pass
      "failing" -> Tone.Fail
      else -> Tone.Neutral
    }
  )

private fun row(envelope: Envelope<Status>, seen: String): FleetRow {
  val status = envelope.data
  val needs = status.needs
  return FleetRow(
    id = envelope.fleet.id,
    name = envelope.fleet.name,
    badge =
      needs.worstWord?.takeIf { needs.waiting > 0 }?.let {
        Badge("${needs.worstCount} $it", toneOf(needs.items.firstOrNull()?.tone))
      },
    open = needs.waiting,
    clear = needs.waiting == 0,
    since = needs.cleared?.let(::localTime),
    pill = pill(status),
    seen = seen
  )
}

val UNREACHABLE: Set<BoardError> =
  setOf(BoardError.Unreachable, BoardError.NoHost, BoardError.Lost, BoardError.TimedOut)

val HOST_LEVEL: Set<BoardError> =
  UNREACHABLE + setOf(BoardError.Busy, BoardError.BoardNotRunning)

fun band(error: BoardError, host: String?, since: String?): Band =
  when (error) {
    BoardError.Busy -> Band("Your host is busy. Trying again.", retry = false)
    BoardError.BoardNotRunning ->
      Band("Your host answers, but the Board is not running.", "Start it on the host.")
    else ->
      Band(
        "Can't reach ${host ?: "your host"} since $since",
        "Check that the host is on, that Hand's Board is running, " +
          "and that this phone has internet."
      )
  }

val UNSAVED =
  Band(
    "The phone could not save its pairings",
    "They work until the app closes. Check the phone's storage.",
    retry = false
  )

class FleetsModel(
  private val transport: Transport,
  private val phone: () -> PhoneInfo?,
  private val unsaved: () -> Boolean = { false },
  private val forgetter: () -> Boolean = { true },
  private val hostForgetter: (String) -> Boolean = { true },
  private val signer: (String) -> SignOutResult = { SignOutResult.Done },
  private val dropped: (Set<String>) -> Unit = {},
  private val checks: () -> AlertChecks? = { null },
  private val clock: () -> String = { hhmm(Date()) }
) : ViewModel() {
  private val mutableState = MutableStateFlow(FleetsState())
  val state: StateFlow<FleetsState> = mutableState

  private val clients = ConcurrentHashMap<String, BoardClient>()
  private val lock = Mutex()
  private val downSince = ConcurrentHashMap<String, String>()
  private val retrying = AtomicBoolean(false)

  suspend fun poll(): Nothing {
    while (true) {
      refresh()
      delay(POLL_MILLIS)
    }
  }

  fun retry() {
    if (!retrying.compareAndSet(false, true)) return
    viewModelScope.launch {
      lock.withLock {
        retrying.set(false)
        round()
      }
    }
  }

  fun alerts(off: Boolean) = mutableState.update { it.copy(alertsOff = off) }

  fun say(text: String?) = mutableState.update { it.copy(notice = text, asking = null, failure = null) }

  fun ask(forgetting: Forgetting?) =
    mutableState.update { it.copy(asking = forgetting, notice = null, failure = null) }

  fun signOut(done: () -> Unit = {}) {
    val state = mutableState.value
    val target = state.asking ?: return
    if (state.signing) return
    viewModelScope.launch { if (signOut(target)) done() }
  }

  suspend fun signOut(target: Forgetting): Boolean {
    mutableState.update { it.copy(signing = true, failure = null, notice = null) }
    val hosts =
      mutableState.value.phone?.hosts.orEmpty().filter { target.endpoint == null || it.endpoint == target.endpoint }
    val leaving = hosts.flatMap { it.fleets.map(PairedFleet::id) }.toSet()
    var failure: SignOutFailure? = null
    var stuck: Forgetting? = null
    for (host in hosts) {
      val result = withContext(Dispatchers.IO) { signer(host.endpoint) }
      if (result != SignOutResult.Done) {
        failure = signOutFailure(host.name, result)
        stuck = Forgetting(host.endpoint, host.name, host.fleets.size)
        break
      }
    }
    refresh()
    val kept = mutableState.value.phone?.fleets.orEmpty().map(PairedFleet::id).toSet()
    withContext(Dispatchers.IO) { dropped(leaving - kept) }
    mutableState.update {
      it.copy(
        signing = false,
        failure = failure,
        asking = stuck,
        alertsOff = it.alertsOff && it.hosts.isNotEmpty()
      )
    }
    return failure == null
  }

  fun forget() {
    val target = mutableState.value.asking ?: return
    viewModelScope.launch { forget(target) }
  }

  suspend fun forget(target: Forgetting) {
    mutableState.update { it.copy(asking = null, notice = null, failure = null) }
    val leaving =
      mutableState.value.phone?.hosts.orEmpty()
        .filter { target.endpoint == null || it.endpoint == target.endpoint }
        .flatMap { it.fleets.map(PairedFleet::id) }
        .toSet()
    val forgotten =
      withContext(Dispatchers.IO) {
        if (target.endpoint == null) forgetter() else hostForgetter(target.endpoint)
      }
    refresh()
    if (forgotten) {
      val kept = mutableState.value.phone?.fleets.orEmpty().map(PairedFleet::id).toSet()
      withContext(Dispatchers.IO) { dropped(leaving - kept) }
    }
    if (forgotten && mutableState.value.hosts.isEmpty()) {
      mutableState.update { it.copy(alertsOff = false) }
    }
    if (!forgotten) say(FORGET_FAILED)
  }

  suspend fun refresh() = lock.withLock { round() }

  suspend fun checkApp() {
    val fleets = mutableState.value.phone?.hosts.orEmpty().mapNotNull { it.fleets.firstOrNull() }
    val found =
      coroutineScope {
        fleets
          .map { fleet ->
            async {
              try {
                clients.getOrPut(fleet.id) { BoardClient(fleet.id, transport) }.meta().androidLatest
              } catch (_: BoardError) {
                null
              }
            }
          }
          .awaitAll()
      }
    mutableState.update { it.copy(appLatest = newestApp(found.filterNotNull())) }
  }

  private suspend fun round() {
    val info = withContext(Dispatchers.IO) { phone() }
    val unsaved = withContext(Dispatchers.IO) { unsaved() }
    val seen = withContext(Dispatchers.IO) { checks() }
    val now = clock()
    val known = mutableState.value.rows.associateBy { it.id }
    val hosts = info?.hosts.orEmpty()
    val order = hosts.map(PairedHost::endpoint)
    clients.keys.retainAll(info?.fleets.orEmpty().map(PairedFleet::id).toSet())
    downSince.keys.retainAll(order.toSet())
    mutableState.update {
      it.copy(
        hosts = it.hosts.filter { group -> group.endpoint in order },
        loaded = it.loaded || hosts.isEmpty(),
        phone = info,
        checks = seen,
        band = UNSAVED.takeIf { unsaved }
      )
    }
    coroutineScope { hosts.forEach { host -> launch { group(host, order, known, now) } } }
  }

  private suspend fun group(
    host: PairedHost,
    order: List<String>,
    known: Map<String, FleetRow>,
    now: String
  ) {
    val before = host.fleets.map { known[it.id] ?: FleetRow(it.id, it.name.ifBlank { it.id }) }
    val rows = before.toMutableList()
    val failures = arrayOfNulls<BoardError>(rows.size)
    var reached = false
    fun failure() =
      failures.firstNotNullOfOrNull { it?.takeUnless { error -> reached && error in UNREACHABLE } }
    fun failed() =
      failure()?.let {
        val since =
          if (it in UNREACHABLE) downSince.getOrPut(host.endpoint) { now } else null
        band(it, host.name, since)
      }
    fun land(band: (HostGroup?) -> Band?) =
      mutableState.update { state ->
        val held = state.hosts.associateBy(HostGroup::endpoint)
        val group =
          HostGroup(host.endpoint, host.id, host.name, rows.toList(), band(held[host.endpoint]))
        val landed = held + (host.endpoint to group)
        state.copy(hosts = order.mapNotNull(landed::get), loaded = true)
      }
    coroutineScope {
      before.forEachIndexed { index, row ->
        launch {
          try {
            rows[index] = fetch(row.id, row, now)
            reached = true
          } catch (error: BoardError) {
            if (error !in UNREACHABLE) reached = true
            when (error) {
              BoardError.Unpaired -> {
                clients.remove(row.id)
                rows[index] = row.copy(paired = false)
              }
              in HOST_LEVEL -> {
                failures[index] = error
                if (error in UNREACHABLE) rows[index] = row.copy(stale = true)
              }
              else -> rows[index] = row.copy(unreadable = true, stale = false)
            }
          }
          land { failed() ?: it?.band?.takeUnless { reached } }
        }
      }
    }
    if (failure() !in UNREACHABLE) downSince.remove(host.endpoint)
    land { failed() }
  }

  private suspend fun fetch(id: String, before: FleetRow, now: String): FleetRow {
    val client = clients.getOrPut(id) { BoardClient(id, transport) }
    return when (val poll = client.status()) {
      is Poll.Changed -> row(poll.envelope, now)
      Poll.Unchanged -> before.copy(seen = now, unreadable = false, stale = false)
    }
  }
}
