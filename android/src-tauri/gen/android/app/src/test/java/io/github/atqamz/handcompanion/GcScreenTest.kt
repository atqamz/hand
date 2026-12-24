package io.github.atqamz.handcompanion

import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import org.junit.Rule
import org.junit.Test

private val oldFilesNeed = Need("artifacts", null, "12 old files in reports/ and shots/", "OLD FILES", "neutral", null)

private val dryRun =
  boardJson.decodeFromString(GcData.serializer(), gcJson).let { data ->
    val shown = gcShown(data)
    GcState(
      data = data,
      shown = shown,
      ticked = shown.filter { !it.inUse }.map { it.path }.toSet(),
      loading = false
    )
  }

private val supervisor = Supervisor("s2", "claude", "opus", null, "running", true, 0, false)

private fun oldFilesScreen(state: FleetState) = state.copy(supervisor = supervisor, open = "artifacts:null")

class GcScreenTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2400))

  private fun shot(dark: Boolean, gc: GcState) =
    paparazzi.snapshot {
      HandTheme(dark) {
        FleetScreen(
          "f000000000003",
          oldFilesScreen(
            FleetState(
              name = "atlas",
              pill = Badge("blocked", Tone.Wait),
              waiting = 1,
              tone = Tone.Wait,
              loaded = true,
              tab = Tab.Needs,
              entries = entriesOf(listOf(oldFilesNeed)),
              open = ""
            )
          ),
          {},
          {},
          {},
          {},
          {},
          {},
          {},
          {},
          { _, _ -> },
          {},
          {},
          oldFiles = { OldFilesBody(gc, {}, {}, {}, {}, {}, {}) },
          chat = {}
        ) {}
      }
    }

  @Test fun dryRunLight() = shot(false, dryRun)

  @Test fun dryRunDark() = shot(true, dryRun)

  @Test fun confirmLight() = shot(false, dryRun.copy(confirming = true))

  @Test fun confirmDark() = shot(true, dryRun.copy(confirming = true))
}
