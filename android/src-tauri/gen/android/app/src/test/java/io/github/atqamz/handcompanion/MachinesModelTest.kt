package io.github.atqamz.handcompanion

import java.util.Date
import java.util.TimeZone
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test

class MachinesModelTest {
  private val zone = TimeZone.getDefault()

  @Before fun utc() = TimeZone.setDefault(TimeZone.getTimeZone("UTC"))

  @After fun restore() = TimeZone.setDefault(zone)

  @Test
  fun aMachineLineSaysWhatTheBoardKnows() {
    val now = Date(epoch("2026-11-09T11:30:00Z")!!)
    listOf(
      Machine("studio", "connected") to "no worker",
      Machine("studio", "connected", working = 2, openOrders = 1) to "2 working",
      Machine("loft", "paired") to "paired",
      Machine("attic", "unreachable", 2, 1, "2026-11-09T11:02:00Z") to "unreachable since 11:02 · 1 order held",
      Machine("attic", "unreachable", 0, 2, "2026-11-08T23:50:00.123456789Z") to "unreachable since 8 Nov 23:50 · 2 orders held",
      Machine("attic", "connected", 1, 1, needsUpdate = true) to "needs update · 1 order held",
      Machine("attic", "unreachable", lastSeen = "2026-11-09T11:02:00Z", needsUpdate = true) to "needs update, not heard since 11:02"
    ).forEach { (machine, line) -> assertEquals(line, machineLine(machine, now)) }
  }

  @Test
  fun aTaskRowNamesTheMachineOfItsLiveWorkerOnly() {
    val machines = listOf(Machine("studio", "connected"), Machine("attic", "unreachable"))
    fun row(status: String, machine: String, state: String = "running") =
      boardJson.decodeFromString<TaskRow>(
        """{"ref":"t22","title":"Speed up the tests","state":"$state","attempt":{"ref":"a32","status":"$status","machine":"$machine"}}"""
      )
    listOf(
      row("running", "studio") to "running · studio",
      row("running", "attic") to "unreachable · attic",
      row("launching", "attic") to "unreachable · attic",
      row("running", "attic", "waiting") to "waiting · attic",
      row("done", "attic") to "running",
      row("running", "") to "running"
    ).forEach { (task, meta) -> assertEquals(meta, taskMeta(TaskLine(task, 0), machines)) }
  }
}
