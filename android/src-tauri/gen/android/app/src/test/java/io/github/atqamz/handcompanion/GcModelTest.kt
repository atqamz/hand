package io.github.atqamz.handcompanion

import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val GC_FLEET = "f000000000004"

internal val gcJson =
  """{"older_than":"30d","groups":[""" +
    """{"path":"shots/t7","files":2,"bytes":2097152,"oldest":"2026-09-01T00:00:00Z","task":"t7","task_status":"done"},""" +
    """{"path":"reports/t12","files":9,"bytes":1363148800,"oldest":"2026-08-20T00:00:00Z","task":"t12","task_status":"active","in_use":true,"reason":"active task"},""" +
    """{"path":"reports/t3","files":1,"bytes":524288,"oldest":"2026-08-02T00:00:00Z"}],""" +
    """"total_files":12,"total_bytes":1365770240,"digest":"d1"}"""

private class GcBoard(
  private val features: List<String> = listOf("events", "gc"),
  var read: () -> Raw = {
    Raw(200, """{"version":1,"fleet":{"id":"$GC_FLEET","name":"atlas"},"data":$gcJson}""")
  },
  var remove: () -> Raw = {
    Raw(
      200,
      """{"version":1,"fleet":{"id":"$GC_FLEET","name":"atlas"},"receipt":"Deleted 3 files (2.5 MiB)",""" +
        """"data":{"older_than":"30d","groups":["shots/t7","reports/t3"],"removed_files":3,"removed_bytes":2621440,"failed":[]}}"""
    )
  }
) : Transport {
  val calls = CopyOnWriteArrayList<String>()
  val bodies = CopyOnWriteArrayList<String>()

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    if (post) bodies += body.orEmpty()
    return when (path) {
      "/api/v1/session" -> Raw(200, """{"version":1,"fleet":{"id":"$GC_FLEET","name":"atlas"},"data":{"csrf":"tok"}}""")
      "/api/v1/meta" ->
        Raw(200, """{"version":1,"data":{"features":${features.joinToString(",", "[", "]") { "\"$it\"" }}}}""")
      "/api/v1/gc?older_than=30d" -> read()
      "/api/v1/gc" -> remove()
      else -> Raw(404, """{"error":{"status":404,"code":"not_found","message":"not found"}}""")
    }
  }
}

class GcModelTest {
  private fun loaded(board: GcBoard = GcBoard()) = runBlocking {
    val model = GcModel(GC_FLEET, board)
    model.load()
    model
  }

  @Test
  fun theListTicksOnlyTheGroupsNotInUseAndLargestFirst() {
    val state = loaded().state.value
    assertEquals(listOf("reports/t12", "shots/t7", "reports/t3"), state.shown.map { it.path })
    assertEquals(setOf("shots/t7", "reports/t3"), state.ticked)
    assertEquals(3, state.pickedFiles)
    assertEquals(2097152L + 524288L, state.pickedBytes)
  }

  @Test
  fun aBoardWithoutTheGcFeatureAsksForNoListAndKeepsTheCommand() {
    val board = GcBoard(features = listOf("events"))
    val state = loaded(board).state.value
    assertFalse(state.available)
    assertEquals(listOf("GET /api/v1/meta"), board.calls.toList())
  }

  @Test
  fun aDeleteSendsTheTickedGroupsWithTheListsTotalsAndDigest() = runBlocking {
    val board = GcBoard()
    val model = loaded(board)
    model.ask()
    assertTrue(model.state.value.confirming)
    model.remove()
    assertEquals(
      """{"older_than":"30d","groups":["shots/t7","reports/t3"],"expect_files":3,"expect_bytes":2621440,"digest":"d1"}""",
      board.bodies.single()
    )
    assertEquals("Deleted 3 files (2.5 MiB)", model.state.value.note)
    assertFalse(model.state.value.noteWarn)
    assertFalse(model.state.value.deleting)
  }

  @Test
  fun nothingTickedAsksForNoConfirmationAndSendsNothing() = runBlocking {
    val board = GcBoard()
    val model = loaded(board)
    model.toggle("shots/t7")
    model.toggle("reports/t3")
    model.ask()
    model.remove()
    assertFalse(model.state.value.confirming)
    assertTrue(board.bodies.isEmpty())
  }

  @Test
  fun aTickChangeAfterTheConfirmationAsksAgain() {
    val model = loaded()
    model.ask()
    assertTrue(model.state.value.confirming)
    model.toggle("reports/t3")
    assertFalse(model.state.value.confirming)
    assertEquals(2, model.state.value.pickedFiles)
  }

  @Test
  fun aRefusedStaleSelectionDeletesNothingAndReadsTheListAgain() = runBlocking {
    val board =
      GcBoard(
        remove = {
          Raw(
            409,
            """{"error":{"status":409,"code":"conflict","message":"the files changed since the list was made"}}"""
          )
        }
      )
    val model = loaded(board)
    model.ask()
    model.remove()
    assertEquals(2, board.calls.count { it == "GET /api/v1/gc?older_than=30d" })
    val state = model.state.value
    assertTrue(state.noteWarn)
    assertTrue(state.note!!.startsWith("The files changed since the list was made. Nothing was deleted"))
    assertFalse(state.deleting)
    assertNotNull(state.data)
  }

  @Test
  fun aDeleteTheBoardRanButAnswerUnreadableSaysSoAndReadsTheListAgain() = runBlocking {
    val board = GcBoard(remove = { Raw(200, "{") })
    val model = loaded(board)
    model.remove()
    assertEquals("The delete ran, but the Board's answer could not be read.", model.state.value.note)
    assertTrue(model.state.value.noteWarn)
    assertEquals(2, board.calls.count { it == "GET /api/v1/gc?older_than=30d" })
  }

  @Test
  fun aLostConnectionDuringADeleteSaysTheFilesMayBeGone() = runBlocking {
    val board = GcBoard(remove = { throw BoardError.Lost })
    val model = loaded(board)
    model.remove()
    assertTrue(model.state.value.note!!.contains("may or may not be deleted"))
    assertTrue(model.state.value.noteWarn)
  }

  @Test
  fun anUnpairedCompanionIsToldSoOnDeleteAndRead() = runBlocking {
    var gone = false
    val board =
      GcBoard(
        read = { if (gone) throw BoardError.Unpaired else GcBoard().read() },
        remove = {
          gone = true
          throw BoardError.Unpaired
        }
      )
    val deleting = loaded(board)
    deleting.remove()
    assertTrue(deleting.state.value.unpaired)
    val reading = loaded(GcBoard(read = { throw BoardError.Unpaired }))
    assertTrue(reading.state.value.unpaired)
    assertNull(reading.state.value.problem)
  }

  @Test
  fun aFailedReadKeepsNoDeleteOpen() {
    val state = loaded(GcBoard(read = { throw BoardError.TimedOut })).state.value
    assertEquals("The Board did not answer in time.", state.problem)
    assertEquals(0, state.pickedFiles)
  }

  @Test
  fun moreThanFortyGroupsShowTheLargestAndCountTheRest() {
    val groups = (1..45).map { GcGroup("reports/t$it", 1, it.toLong()) }
    val shown = gcShown(GcData(groups = groups))
    assertEquals(GC_MAX_GROUPS, shown.size)
    assertEquals("reports/t45", shown.first().path)
    assertEquals("reports/t6", shown.last().path)
  }

  @Test
  fun sizesReadLikeTheBoardsAndDesktops() {
    assertEquals("512 B", gcSize(512))
    assertEquals("1 KiB", gcSize(1024))
    assertEquals("2.5 MiB", gcSize(2621440))
    assertEquals("1 file (512 B)", gcCount(1, 512))
    assertEquals("0 files (0 B)", gcCount(0, 0))
  }
}
