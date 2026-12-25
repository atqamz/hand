package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val utc: TimeZone = TimeZone.getTimeZone("UTC")

private fun alert(seq: Long, kind: String, ref: String, text: String) =
  AlertReceipt(seq, "2026-11-24T09:00:00Z", kind, ref, text, ackedAt = "2026-11-24T09:00:04Z", delaySeconds = 4)

private val mixed =
  AlertsState(
    data =
      AlertsData(
        stats = AlertStats(total = 4, p50 = 4),
        alerts =
          listOf(
            alert(4, "decision.asked", "d12", "t40 decision: Pick a version"),
            alert(3, "attempt.failed", "a4", "a4 failed: boom"),
            alert(2, "supervisor.blocked", "supervisor", "supervisor s3 blocked: a key"),
            alert(1, "update.failed", "update", "the hourly update has failed")
          )
      ),
    loading = false
  )

private const val DECISION = "Decision asked d12, t40: Pick a version, Tue 24 Nov 09:00"
private const val WORKER = "Worker failed a4, boom, Tue 24 Nov 09:00"
private const val SUPERVISOR = "Supervisor needs you, supervisor s3 blocked: a key, Tue 24 Nov 09:00"
private const val UPDATE = "Update failed, the hourly update has failed, Tue 24 Nov 09:00"

class AlertsTapsTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2400), snapshotHandler = frames)

  private fun <T> read(onOpen: (AlertOpens) -> Unit, state: AlertsState = mixed, read: Taps.() -> T): T {
    lateinit var view: View
    var result: Result<T>? = null
    frames.onFrame = { result = runCatching { Taps(view).read() } }
    paparazzi.snapshot {
      view = LocalView.current
      HandTheme(false) { AlertsScreen(state, {}, {}, onOpen, utc) }
    }
    return checkNotNull(result).getOrThrow()
  }

  @Test
  fun eachRowOpensItsOwnItem() {
    val opened = mutableListOf<AlertOpens>()
    read({ opened += it }) {
      tap(WORKER)
      tap(SUPERVISOR)
      tap(DECISION)
    }
    assertEquals(
      listOf(
        AlertOpens.Page(ThreadTarget.Attempt("a4")),
        AlertOpens.Needs,
        AlertOpens.Page(ThreadTarget.Decision("d12"))
      ),
      opened
    )
  }

  @Test
  fun aRowWithoutAnItemCannotBeTappedAndTheOthersAreBigEnough() {
    read({}) {
      assertTrue("${labels()}", UPDATE in labels())
      assertTrue(runCatching { tap(UPDATE) }.isFailure)
      assertEquals(emptyList<String>(), undersized())
      for (row in listOf(DECISION, WORKER, SUPERVISOR)) assertTrue(row, size(row).second >= 48f)
    }
  }

  @Test
  fun retryIsBigEnoughToo() {
    read({}, AlertsState(loading = false, problem = "no")) { assertEquals(emptyList<String>(), undersized()) }
  }
}
