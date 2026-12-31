package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test

private const val LONG_RUNNER = "attic-server-with-a-very-long-name-01234"
private const val LONG_HOST = "studio-workstation-in-the-back-room.example"

private fun row(ref: String, title: String, state: String, machine: String) =
  TaskRow(ref, title, state, attempt = RowAttempt("running", machine))

private fun fleet(machines: List<Machine>, host: String = "studio", runner: String = "attic") =
  FleetState(
    name = "kiln",
    pill = Badge("ready", Tone.Pass),
    loaded = true,
    tab = Tab.Tasks,
    machines = machines,
    tasks =
      TasksState(
        loaded = true,
        groups =
          listOf(
            TaskGroup(
              "Active",
              3,
              listOf(
                row("t21", "Draw the new price page", "running", host),
                row("t22", "Speed up the search tests", "running", runner),
                row("t23", "Check every link in the docs", "waiting", runner)
              )
            ),
            TaskGroup("Inbox", 1, listOf(TaskRow("t24", "Write the release notes", "idle")))
          ),
        finished = 2
      )
  )

private val two = fleet(listOf(Machine("studio", "connected", 1), Machine("attic", "connected", 2)))

private val asleep =
  fleet(listOf(Machine("studio", "connected", 1), Machine("attic", "unreachable", 2, 1, "2026-11-09T11:02:00Z")))

private val outdated =
  fleet(
    listOf(
      Machine("studio", "connected", 1),
      Machine("attic", "connected", 2, 1, needsUpdate = true),
      Machine("loft", "paired")
    )
  )

private fun Paparazzi.fleetShot(dark: Boolean, state: FleetState, shown: (View) -> Unit = {}) =
  snapshot {
    HandTheme(dark) {
      shown(LocalView.current)
      FleetScreen("f000000000003", state, {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, chat = {}) {}
    }
  }

class MachinesScreenTest {
  private val zone = TimeZone.getDefault()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5)

  @Before fun utc() = TimeZone.setDefault(TimeZone.getTimeZone("UTC"))

  @After fun restore() = TimeZone.setDefault(zone)

  private fun shot(dark: Boolean, state: FleetState) = paparazzi.fleetShot(dark, state)

  @Test fun machinesLight() = shot(false, two)

  @Test fun machinesDark() = shot(true, two)

  @Test fun machinesUnreachableLight() = shot(false, asleep)

  @Test fun machinesUnreachableDark() = shot(true, asleep)

  @Test fun machinesUpdateLight() = shot(false, outdated)

  @Test fun machinesUpdateDark() = shot(true, outdated)
}

class MachinesReaderScreenTest {
  private val zone = TimeZone.getDefault()
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Before fun utc() = TimeZone.setDefault(TimeZone.getTimeZone("UTC"))

  @After fun restore() = TimeZone.setDefault(zone)

  @Test
  fun aScreenReaderReadsAMachineAndItsLineTogether() {
    lateinit var view: View
    var checked = false
    frames.onFrame = {
      val taps = Taps(view)
      assertTrue("unreachable · attic" in taps.labels())
      assertTrue(taps.heading("Machines"))
      assertEquals(taps.rect("attic"), taps.rect("unreachable since 9 Nov 11:02 · 1 order held"))
      checked = true
    }
    paparazzi.fleetShot(false, asleep) { view = it }
    assertTrue(checked)
  }
}

class MachinesLargeTextScreenTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(fontScale = 2f))

  private val zone = TimeZone.getDefault()

  private val long =
    fleet(
      listOf(Machine(LONG_HOST, "connected", 1), Machine(LONG_RUNNER, "unreachable", 2, 12, "2026-11-09T11:02:00Z")),
      LONG_HOST,
      LONG_RUNNER
    )

  @Before fun utc() = TimeZone.setDefault(TimeZone.getTimeZone("UTC"))

  @After fun restore() = TimeZone.setDefault(zone)

  @Test fun machinesLongNamesLight() = paparazzi.fleetShot(false, long)

  @Test fun machinesLongNamesDark() = paparazzi.fleetShot(true, long)
}
