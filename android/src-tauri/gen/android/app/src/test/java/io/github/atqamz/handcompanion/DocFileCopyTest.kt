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

private class FileBoard(var size: Long) : Transport {
  var fail: BoardError? = null
  var reads = 0

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    reads++
    fail?.let { throw it }
    return Raw(
      200,
      """{"version":1,"fleet":{"id":"$COPY_FLEET","name":"atlas"},"data":{"path":"reports/flow.bin","name":"flow.bin","kind":"binary","text":false,"size":$size}}"""
    )
  }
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
  fun aFileThatWasEmptyAtLoadIsCopiedAfterItGrows() = runBlocking {
    val board = FileBoard(0)
    val blocks = FileBlocks()
    val model = DocModel(COPY_FLEET, "reports/flow.bin", board, files = whole, ranges = blocks)
    model.load()
    assertEquals(0L, model.state.value.node?.size)
    board.size = 2_048
    val out = ByteArrayOutputStream()
    assertNull(model.copyTo(out))
    assertEquals(2_048, out.size())
    assertEquals(((1_024 % 251).toByte()), out.toByteArray()[1_024])
    assertEquals(2, board.reads)
    assertTrue(blocks.asked.isNotEmpty())
  }

  @Test
  fun aFileThatGrowsAfterLoadIsCopiedAtItsFreshSize() = runBlocking {
    val board = FileBoard(4_096)
    val blocks = FileBlocks()
    val model = DocModel(COPY_FLEET, "reports/flow.bin", board, files = whole, ranges = blocks)
    model.load()
    board.size = 300_000
    val out = ByteArrayOutputStream()
    assertNull(model.copyTo(out))
    assertEquals(300_000, out.size())
    assertEquals(((299_999 % 251).toByte()), out.toByteArray()[299_999])
    assertEquals(2, board.reads)
    assertEquals(((300_000 + STREAM_BLOCK - 1) / STREAM_BLOCK).toLong(), blocks.asked.size.toLong())
  }

  @Test
  fun aFreshEmptyFileIsAnEmptyCopyOnlyAfterTheFreshRead() = runBlocking {
    val board = FileBoard(0)
    val blocks = FileBlocks()
    val model = DocModel(COPY_FLEET, "reports/flow.bin", board, files = whole, ranges = blocks)
    model.load()
    val out = ByteArrayOutputStream()
    assertNull(model.copyTo(out))
    assertEquals(0, out.size())
    assertEquals(2, board.reads)
    assertTrue(blocks.asked.isEmpty())
  }

  @Test
  fun aMetadataFailureLeavesTheOutputEmpty() = runBlocking {
    val board = FileBoard(2_048)
    val blocks = FileBlocks()
    val model = DocModel(COPY_FLEET, "reports/flow.bin", board, files = whole, ranges = blocks)
    model.load()
    board.fail = BoardError.Unreachable
    val out = ByteArrayOutputStream()
    val problem = model.copyTo(out)
    assertNotNull(problem)
    assertEquals(0, out.size())
    assertEquals(2, board.reads)
    assertTrue(blocks.asked.isEmpty())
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
