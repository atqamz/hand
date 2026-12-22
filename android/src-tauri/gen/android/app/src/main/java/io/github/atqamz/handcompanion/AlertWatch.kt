package io.github.atqamz.handcompanion

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.Future
import kotlinx.serialization.json.JsonPrimitive

const val STALE_MS = 30 * 60 * 1000L

data class AlertChecks(val at: Map<String, Long>, val since: Long?, val now: Long)

data class HostCheck(val host: String, val at: Long?, val since: Long?, val stale: Boolean)

fun parseChecks(text: String?): Map<String, Long> {
  val root = parse(text)
  return root.mapNotNull { (fleet, value) ->
      val seconds = (value as? JsonPrimitive)?.content?.toLongOrNull() ?: return@mapNotNull null
      fleet to seconds * 1000
    }
    .toMap()
}

fun clockText(ms: Long, zone: TimeZone = TimeZone.getDefault()): String =
  SimpleDateFormat("HH:mm", Locale.US).apply { timeZone = zone }.format(Date(ms))

fun hostChecks(info: PhoneInfo?, checks: AlertChecks): List<HostCheck> =
  info?.hosts.orEmpty().map { host ->
    val at = host.fleets.mapNotNull { checks.at[it.id] }.maxOrNull()
    val basis = at ?: checks.since
    HostCheck(host.name, at, basis, basis != null && checks.now - basis >= STALE_MS)
  }

fun lastChecked(hosts: List<HostCheck>, zone: TimeZone = TimeZone.getDefault()): String? =
  hosts.mapNotNull { it.at }.maxOrNull()?.let { "Last checked ${clockText(it, zone)}" }

fun notArriving(hosts: List<HostCheck>, zone: TimeZone = TimeZone.getDefault()): String? {
  val stale = hosts.filter { it.stale }
  if (stale.isEmpty()) return null
  return "No check reached " +
    stale.joinToString(", ") { "${it.host} since ${clockText(it.since ?: 0, zone)}" } +
    " in 30 minutes."
}

fun noticeLine(hosts: List<HostCheck>, zone: TimeZone = TimeZone.getDefault()): String? =
  notArriving(hosts, zone) ?: lastChecked(hosts, zone)

class AlertWorker(private val create: () -> ExecutorService = Executors::newSingleThreadExecutor) {
  @Volatile private var executor = create()
  @Volatile private var life = Any()
  private var probe: Future<*>? = null

  fun execute(task: (replaced: () -> Boolean) -> Unit) {
    val own = life
    executor.execute { if (own === life) task { own !== life } }
  }

  fun retire() {
    life = Any()
  }

  fun replaceIfStuck(): Boolean {
    val stuck = probe?.isDone == false
    if (stuck) {
      val old = executor
      executor = create()
      retire()
      old.shutdownNow()
    }
    probe = executor.submit {}
    return stuck
  }

  fun shutdown() = executor.shutdown()
}

interface WatchdogEffects {
  fun elapsedMs(): Long

  fun armWatchdog(delayMs: Long)

  fun restart(reason: String)
}

class Watchdog(private val effects: WatchdogEffects) {
  private var since = 0L
  private var latest = Long.MAX_VALUE

  fun start(nowMs: Long, asleep: Boolean) {
    since = nowMs
    arm(asleep)
  }

  fun arm(asleep: Boolean) {
    val every = if (asleep) ASLEEP_EVERY_MS else AWAKE_EVERY_MS
    val next = effects.elapsedMs() + every + every * 3 / 4
    if (next >= latest) return
    latest = next
    effects.armWatchdog(every)
  }

  fun onAlarm(nowMs: Long, lastMs: Long?, asleep: Boolean) {
    latest = Long.MAX_VALUE
    arm(asleep)
    val quiet = nowMs - maxOf(lastMs ?: 0L, since)
    val limit = if (asleep) ASLEEP_STALL_MS else AWAKE_STALL_MS
    if (quiet >= limit) effects.restart("no finished check for ${quiet / 60_000} min")
  }

  companion object {
    const val AWAKE_EVERY_MS = 5 * 60 * 1000L
    const val ASLEEP_EVERY_MS = IdleCycle.POLL_MAX_MS
    const val AWAKE_STALL_MS = 3 * 60 * 1000L
    const val ASLEEP_STALL_MS = IdleCycle.POLL_MAX_MS + AWAKE_EVERY_MS
  }
}
