package io.github.atqamz.handcompanion

import java.io.ByteArrayOutputStream
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val COPY_FLEET = "f000000000007"

private class FileBoard(private val size: Long) : Transport {
  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?) =
    Raw(
      200,
      """{"version":1,"fleet":{"id":"$COPY_FLEET","name":"atlas"},"data":{"path":"reports/flow.bin","name":"flow.bin","kind":"binary","text":false,"size":$size}}"""
    )
}

private class FileBlocks : FileRange {
  val asked = CopyOnWriteArrayList<Pair<Long, Long>>()

  override fun range(fleet: String, route: String, from: Long, to: Long): ByteArray {
    asked += from to to
    return ByteArray((to - from + 1).toInt()) { index -> ((from + index) % 251).toByte() }
  }
}

class DocFileCopyTest {
  @get:Rule val main = MainRule()

  private val whole = FileSource { _, _ -> throw AssertionError("an export is never fetched whole") }

  @Test
  fun aFileOverTheBodyCapIsCopiedInRangeBlocks() = runBlocking {
    val size = 16L * 1024 * 1024 + 12_345
    val blocks = FileBlocks()
    val model = DocModel(COPY_FLEET, "reports/flow.bin", FileBoard(size), files = whole, ranges = blocks)
    model.load()
    assertEquals(DocBody.Notice, docBody(model.state.value))
    val out = ByteArrayOutputStream()
    assertNull(model.copyTo(out))
    assertEquals(size, out.size().toLong())
    val bytes = out.toByteArray()
    for (at in listOf(0, 1_024, 1_048_576, (16 * 1024 * 1024), bytes.lastIndex)) {
      assertEquals("byte at $at", ((at % 251).toByte()), bytes[at])
    }
    assertTrue(blocks.asked.isNotEmpty())
    assertTrue(blocks.asked.all { (from, to) -> to - from + 1 in 1..STREAM_BLOCK.toLong() })
    assertTrue(blocks.asked.any { it.first == 0L })
    assertTrue(blocks.asked.any { it.second == size - 1 })
    assertEquals((size + STREAM_BLOCK - 1) / STREAM_BLOCK, blocks.asked.size.toLong())
  }

  @Test
  fun aRangeFailureLeavesNoFileAndReturnsASentence() = runBlocking {
    val model =
      DocModel(
        COPY_FLEET,
        "reports/flow.bin",
        FileBoard(2_000),
        files = whole,
        ranges = FileRange { _, _, _, _ -> throw FileFailed(BoardError.Unreachable) }
      )
    model.load()
    val out = ByteArrayOutputStream()
    val problem = model.copyTo(out)
    assertNotNull(problem)
    assertEquals(0, out.size())
  }
}
