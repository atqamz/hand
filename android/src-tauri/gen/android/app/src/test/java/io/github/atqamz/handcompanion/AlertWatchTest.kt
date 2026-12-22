package io.github.atqamz.handcompanion

import java.util.TimeZone
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val MIN = 60 * 1000L
private val UTC = TimeZone.getTimeZone("UTC")

private class WatchdogTime : WatchdogEffects {
  var now = 0L
  var lastCheck: Long? = null
  var asleep = false
  var armed = mutableListOf<Long>()
  var restarts = mutableListOf<String>()
  var alarmAt: Long? = null
  lateinit var dog: Watchdog

  fun feedChecksEvery(ms: Long?) {
    feed = ms
  }

  private var feed: Long? = null
  private var fedAt = 0L

  fun advance(ms: Long) {
    val end = now + ms
    while (true) {
      val nextFeed = feed?.let { fedAt + it }?.takeIf { it <= end }
      val nextAlarm = alarmAt?.takeIf { it <= end }
      val next = listOfNotNull(nextFeed, nextAlarm).minOrNull() ?: break
      now = next
      if (nextFeed == next) {
        fedAt = next
        lastCheck = next
      } else {
        alarmAt = null
        dog.onAlarm(now, lastCheck, asleep)
      }
    }
    now = end
  }

  override fun elapsedMs() = now

  override fun armWatchdog(delayMs: Long) {
    armed += delayMs
    alarmAt = now + delayMs
  }

  override fun restart(reason: String) {
    restarts += reason
    feed = if (restoreOnRestart) 10_000L else null
    fedAt = now
  }

  var restoreOnRestart = true
}

class AlertWatchTest {
  private val time = WatchdogTime()
  private val dog = Watchdog(time).also { time.dog = it }

  @Test
  fun aFeedThatKeepsFinishingChecksIsNeverRestarted() {
    time.feedChecksEvery(28_000)
    dog.start(time.now, false)
    time.advance(120 * MIN)

    assertEquals(emptyList<String>(), time.restarts)
  }

  @Test
  fun aStalledFeedIsRestartedAtTheNextWatchdogAlarmAndLogsWhy() {
    time.feedChecksEvery(28_000)
    dog.start(time.now, false)
    time.advance(20 * MIN)
    assertEquals(emptyList<String>(), time.restarts)

    time.feedChecksEvery(null)
    time.advance(4 * MIN)
    assertEquals(emptyList<String>(), time.restarts)
    time.advance(6 * MIN)

    assertEquals(1, time.restarts.size)
    assertTrue(time.restarts.single(), time.restarts.single().startsWith("no finished check for "))
  }

  @Test
  fun aRestartThatBringsTheChecksBackEndsTheRestarts() {
    time.feedChecksEvery(null)
    dog.start(time.now, false)
    time.advance(10 * MIN)
    assertEquals(1, time.restarts.size)

    time.advance(60 * MIN)
    assertEquals(1, time.restarts.size)
  }

  @Test
  fun aFeedThatStaysSilentIsRestartedAgainAtEachAlarm() {
    time.restoreOnRestart = false
    dog.start(time.now, false)
    time.advance(20 * MIN)

    assertEquals(4, time.restarts.size)
  }

  @Test
  fun aNewServiceGetsAFullWindowBeforeItIsJudged() {
    time.now = 500 * MIN
    dog.start(time.now, false)
    time.advance(2 * MIN)

    assertEquals(emptyList<String>(), time.restarts)
  }

  @Test
  fun anAsleepPhoneIsJudgedByThePollBackoffAndAlarmedLessOften() {
    time.asleep = true
    dog.start(time.now, true)
    assertEquals(listOf(Watchdog.ASLEEP_EVERY_MS), time.armed)

    time.advance(Watchdog.ASLEEP_EVERY_MS)
    assertEquals(emptyList<String>(), time.restarts)
    assertEquals(listOf(Watchdog.ASLEEP_EVERY_MS, Watchdog.ASLEEP_EVERY_MS), time.armed)

    time.advance(Watchdog.ASLEEP_EVERY_MS)
    assertEquals(1, time.restarts.size)
  }

  @Test
  fun aWakePullsAPendingAlarmInAndShortScreenCyclesDoNotPushItOut() {
    for ((slept, armed) in
      listOf(
        MIN to listOf(Watchdog.ASLEEP_EVERY_MS, Watchdog.AWAKE_EVERY_MS),
        Watchdog.ASLEEP_EVERY_MS - 10_000 to listOf(Watchdog.ASLEEP_EVERY_MS, Watchdog.AWAKE_EVERY_MS),
        65 * MIN to listOf(Watchdog.ASLEEP_EVERY_MS)
      )) {
      val phone = WatchdogTime().apply { asleep = true }
      val watch = Watchdog(phone).also { phone.dog = it }
      watch.start(phone.now, true)
      phone.now = slept
      watch.arm(false)
      assertEquals("after $slept ms asleep", armed, phone.armed)
    }

    dog.start(time.now, false)
    repeat(20) {
      time.asleep = true
      dog.arm(true)
      time.advance(3 * MIN)
      time.asleep = false
      dog.arm(false)
      time.advance(3 * MIN)
    }

    assertTrue(time.restarts.toString(), time.restarts.isNotEmpty())
  }

  @Test
  fun aWorkerBlockedSinceTheLastAlarmIsReplacedSoTheRestartRunsAndTheLateTaskStops() {
    val worker = AlertWorker()
    val release = CountDownLatch(1)
    val started = CountDownLatch(1)
    val late = CompletableFuture<Boolean>()
    val next = CompletableFuture<Boolean>()
    try {
      worker.execute { replaced ->
        started.countDown()
        while (release.count > 0) runCatching { release.await() }
        late.complete(replaced())
      }
      assertTrue(started.await(5, TimeUnit.SECONDS))
      assertFalse(worker.replaceIfStuck())
      assertTrue(worker.replaceIfStuck())

      worker.execute { replaced -> next.complete(replaced()) }

      assertFalse(next.get(5, TimeUnit.SECONDS))
      release.countDown()
      assertTrue(late.get(5, TimeUnit.SECONDS))
    } finally {
      release.countDown()
      worker.shutdown()
    }
  }

  @Test
  fun aRetiredWorkerStopsItsRunningTaskAndSkipsTheQueuedOnes() {
    val worker = AlertWorker()
    val release = CountDownLatch(1)
    val started = CountDownLatch(1)
    val late = CompletableFuture<Boolean>()
    val next = CompletableFuture<Boolean>()
    var queued = false
    try {
      worker.execute { replaced ->
        started.countDown()
        release.await()
        late.complete(replaced())
      }
      worker.execute { queued = true }
      assertTrue(started.await(5, TimeUnit.SECONDS))

      worker.retire()
      worker.execute { replaced -> next.complete(replaced()) }
      release.countDown()

      assertTrue(late.get(5, TimeUnit.SECONDS))
      assertFalse(next.get(5, TimeUnit.SECONDS))
      assertFalse(queued)
    } finally {
      release.countDown()
      worker.shutdown()
    }
  }

  private val hosts =
    PhoneInfo(
      "id",
      "core",
      listOf(
        PairedHost("e1", "h1", "laptop", listOf(PairedFleet("f1", "one", 0), PairedFleet("f2", "two", 0))),
        PairedHost("e2", "h2", "server", listOf(PairedFleet("f3", "three", 0)))
      )
    )
  private val noon = 12 * 60 * MIN

  @Test
  fun theCoreAnswersFleetsWithSecondsAndTheAppReadsMilliseconds() {
    assertEquals(mapOf("f1" to 1_000L, "f2" to 60_000L), parseChecks("""{"f1":1,"f2":60,"f3":"x"}"""))
    assertEquals(emptyMap<String, Long>(), parseChecks(null))
    assertEquals(emptyMap<String, Long>(), parseChecks("not json"))
  }

  @Test
  fun aHostLastCheckIsTheLatestOfItsFleetsAndAHostWithNoneUsesTheServiceStart() {
    val checks = AlertChecks(mapOf("f1" to noon - 50 * MIN, "f2" to noon - 3 * MIN), noon - 40 * MIN, noon)
    val checked = hostChecks(hosts, checks)

    assertEquals(listOf("laptop", "server"), checked.map { it.host })
    assertEquals(noon - 3 * MIN, checked[0].at)
    assertFalse(checked[0].stale)
    assertNull(checked[1].at)
    assertEquals(noon - 40 * MIN, checked[1].since)
    assertTrue(checked[1].stale)
  }

  @Test
  fun theLineNamesTheStaleHostsOrElseTheLastCheck() {
    val fresh = hostChecks(hosts, AlertChecks(mapOf("f1" to noon - 90 * 1000, "f3" to noon - 10 * MIN), null, noon))
    assertEquals("Last checked 11:58", lastChecked(fresh, UTC))
    assertEquals("Last checked 11:58", noticeLine(fresh, UTC))

    val stale = hostChecks(hosts, AlertChecks(mapOf("f1" to noon - 90 * 1000, "f3" to noon - 31 * MIN), null, noon))
    assertEquals("No check reached server since 11:29 in 30 minutes.", noticeLine(stale, UTC))
    assertEquals("Last checked 11:58", lastChecked(stale, UTC))
  }

  @Test
  fun noHostAndNoBaselineSaysNothing() {
    assertNull(noticeLine(hostChecks(null, AlertChecks(emptyMap(), null, noon)), UTC))
    assertNull(noticeLine(hostChecks(hosts, AlertChecks(emptyMap(), null, noon)), UTC))
  }
}
