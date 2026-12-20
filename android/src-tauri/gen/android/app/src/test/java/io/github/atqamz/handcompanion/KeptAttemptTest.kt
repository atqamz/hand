package io.github.atqamz.handcompanion

import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val FLEET = "f000000000003"
private const val DIGEST = "0123456789abcdef0123456789abcdef"
private const val REASON = "it has uncommitted changes"

private fun keptDetail(cleaned: Boolean = false, total: Int = 3, paths: Int = total): String {
  val list = (1..paths).joinToString(",") { "\" M file$it.go\"" }
  val attempt =
    """{"ref":"a62","task":"t40","harness":"copilot","status":"succeeded","branch":"hand/t40-a62",""" +
      """"created_at":"2026-11-11T11:10:00Z","ended_at":"2026-11-11T11:31:00Z",""" +
      (if (cleaned) """"cleaned_at":"2026-11-11T12:00:00Z"""" else """"kept":"$REASON"""") +
      "}"
  val dirty =
    if (cleaned) "" else ""","dirty":{"paths":[$list],"total":$total,"digest":"$DIGEST"}"""
  return """{"attempt":$attempt,"task":{"ref":"t40","title":"Pin the luvus version","project":"hand","status":"active"},""" +
    """"state":"ended"$dirty}"""
}

private fun envelope(data: String) =
  Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"cursor":"c1","data":$data}""")

private class KeptBoard(var clean: () -> Raw) : Transport {
  val posts = CopyOnWriteArrayList<List<String?>>()
  var reads = 0

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    if (post) posts += listOf(path, body, csrf)
    return when {
      path == "/api/v1/session" ->
        Raw(200, """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{"csrf":"tok"}}""")
      post && path == "/api/v1/attempt/a62/clean" -> clean()
      path.startsWith("/api/v1/attempt/a62") -> {
        reads++
        envelope(keptDetail())
      }
      else -> Raw(404, """{"error":{"status":404,"code":"not_found","message":"no"}}""")
    }
  }
}

private fun loaded(board: KeptBoard): AttemptModel = AttemptModel(FLEET, "a62", board).also { runBlocking { it.load() } }

class KeptAttemptTest {
  @Test
  fun aKeptAttemptShowsItsReasonAndItsPaths() {
    val attempt = loaded(KeptBoard { envelope(keptDetail(cleaned = true)) })
    val detail = attempt.state.value.detail!!
    assertEquals(REASON, keptReason(detail))
    assertEquals(DIGEST, detail.dirty?.digest)
    assertEquals(3, detail.dirty?.total)
  }

  @Test
  fun aCleanedAttemptHasNoKeptSection() {
    val detail = boardJson.decodeFromString(AttemptDetail.serializer(), keptDetail(cleaned = true))
    assertNull(keptReason(detail))
  }

  @Test
  fun moreChangesThanPathsSaysHowManyAreHidden() {
    val detail = boardJson.decodeFromString(AttemptDetail.serializer(), keptDetail(total = 60, paths = 50))
    assertEquals(KEPT_PATHS_SHOWN + 1, keptPaths(detail.dirty!!).size)
    assertEquals("… and 52 more", keptPaths(detail.dirty!!).last())
  }

  @Test
  fun discardingSendsTheDigestItShowedAndDropsTheSection() = runBlocking {
    val board = KeptBoard { envelope(keptDetail(cleaned = true)) }
    val attempt = loaded(board)
    attempt.armDiscard()
    assertTrue(attempt.state.value.discardArmed)
    attempt.cleanNow(true)
    val post = board.posts.last { it[0] == "/api/v1/attempt/a62/clean" }
    assertEquals("""{"discard":true,"digest":"$DIGEST"}""", post[1])
    assertEquals("tok", post[2])
    val state = attempt.state.value
    assertNull(keptReason(state.detail!!))
    assertFalse(state.discardArmed)
    assertFalse(state.cleaning)
  }

  @Test
  fun cleaningWithoutDiscardSendsNoDiscard() = runBlocking {
    val board = KeptBoard { envelope(keptDetail(cleaned = true)) }
    val attempt = loaded(board)
    attempt.cleanNow(false)
    assertEquals("""{"digest":"$DIGEST"}""", board.posts.last { it[0].orEmpty().endsWith("/clean") }[1])
  }

  @Test
  fun aStaleDigestSaysSoAndReadsTheAttemptAgain() = runBlocking {
    val board =
      KeptBoard { Raw(409, """{"error":{"status":409,"code":"conflict","message":"the changes differ"}}""") }
    val attempt = loaded(board)
    val before = board.reads
    attempt.cleanNow(true)
    assertEquals(
      "The changes in the worktree differ from the list you saw. Nothing was removed.",
      attempt.state.value.notice
    )
    assertNotNull(keptReason(attempt.state.value.detail!!))
    assertTrue(board.reads > before)
  }

  @Test
  fun askingTheSupervisorAppendsOneSettleLineToTheDraft() {
    assertEquals("Settle a62: $REASON", settleLine("a62", REASON))
    assertEquals("Settle a62: $REASON", withLine("", settleLine("a62", REASON)))
    assertEquals("note\nSettle a62: $REASON", withLine("note", settleLine("a62", REASON)))
  }

  @Test
  fun theDiscardQuestionNamesTheFileCount() {
    assertEquals("Discard 1 file in a62 and remove the worktree? The branch is kept.", discardQuestion("a62", 1))
    assertEquals("Discard 3 files in a62 and remove the worktree? The branch is kept.", discardQuestion("a62", 3))
  }

  @Test
  fun aMissingWorktreeDecodesAnEmptyDirtyList() {
    val json =
      """{"attempt":{"ref":"a62","task":"t40","harness":"copilot","status":"stopped",""" +
        """"created_at":"2026-11-11T11:10:00Z","kept":"$REASON"},""" +
        """"task":{"ref":"t40","title":"Pin the luvus version","project":"hand","status":"active"},""" +
        """"state":"ended","dirty":{"paths":[],"total":0,"digest":"$DIGEST"}}"""
    val detail = boardJson.decodeFromString(AttemptDetail.serializer(), json)
    val dirty = detail.dirty!!
    assertEquals(emptyList<String>(), dirty.paths)
    assertTrue(dirty.paths.isEmpty())
    assertEquals(0, dirty.total)
    assertEquals(REASON, keptReason(detail))
  }

  @Test
  fun aDirtyListWithoutPathsDecodesToAnEmptyList() {
    val json =
      """{"attempt":{"ref":"a62","task":"t40","harness":"copilot","status":"stopped",""" +
        """"created_at":"2026-11-11T11:10:00Z","kept":"$REASON"},""" +
        """"task":{"ref":"t40","title":"Pin the luvus version","project":"hand","status":"active"},""" +
        """"state":"ended","dirty":{"total":0,"digest":"$DIGEST"}}"""
    val detail = boardJson.decodeFromString(AttemptDetail.serializer(), json)
    assertEquals(emptyList<String>(), detail.dirty!!.paths)
  }
}
