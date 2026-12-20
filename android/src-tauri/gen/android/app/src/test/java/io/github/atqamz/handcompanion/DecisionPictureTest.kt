package io.github.atqamz.handcompanion

import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

private const val PICTURE_FLEET = "f000000000004"

private fun detail(status: String = "open", answer: String = "") =
  """{"version":1,"fleet":{"id":"$PICTURE_FLEET","name":"atlas"},"data":{"decision":{"ref":"d7","task":"t9",""" +
    """"status":"$status","headline":"Which logo?","answer":"$answer"},"task":{"ref":"t9","title":"Pick a logo"},""" +
    """"body":"Pick one.","options":[{"key":"1","label":"Round","value":"1. Round"},""" +
    """{"key":"2","label":"Other","value":"2. Other","other":true}]}}"""

private class PictureBoard(var features: String = """["answer_attachments","alerts"]""") : Transport {
  val bodies = CopyOnWriteArrayList<String?>()
  var post: () -> Raw = { Raw(200, detail("answered", "1. Round")) }

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw =
    when {
      path == "/api/v1/session" ->
        Raw(200, """{"version":1,"fleet":{"id":"$PICTURE_FLEET","name":"atlas"},"data":{"csrf":"tok"}}""")
      path == "/api/v1/meta" -> Raw(200, """{"version":1,"data":{"features":$features}}""")
      post -> {
        bodies += body
        this.post()
      }
      else -> Raw(200, detail())
    }
}

private class Pictures(var fail: BoardError? = null) : Uploads {
  val names = CopyOnWriteArrayList<String>()

  override fun upload(fleet: String, csrf: String, name: String, bytes: ByteArray): Raw {
    fail?.let { throw it }
    names += name
    return Raw(
      200,
      """{"version":1,"fleet":{"id":"$PICTURE_FLEET","name":"atlas"},"data":{"name":"20261121-101500-${names.size}-$name",""" +
        """"label":"$name","kind":"image","size":${bytes.size}}}"""
    )
  }
}

private class NoDrafts : Drafts {
  override fun read(fleet: String, ref: String) = ""

  override fun write(fleet: String, ref: String, note: String) {}
}

private fun model(board: PictureBoard, uploads: Pictures = Pictures()) =
  DecisionModel(PICTURE_FLEET, "d7", board, NoDrafts(), Dispatchers.Default, uploads)

private fun pic(name: String, bytes: Int = 5): Pick = { Picked(name, bytes.toLong()) { ByteArray(bytes) } }

class DecisionPictureTest {
  @Test
  fun aBoardThatListsAnswerAttachmentsOffersPictures() = runBlocking {
    val on = model(PictureBoard())
    on.checkPictures()
    assertTrue(on.state.value.pictures)
    val off = model(PictureBoard(features = """["alerts"]"""))
    off.checkPictures()
    assertFalse(off.state.value.pictures)
  }

  @Test
  fun aPictureIsUploadedAndItsInboxNameGoesWithTheAnswer() = runBlocking {
    val board = PictureBoard()
    val model = model(board)
    model.load()
    model.checkPictures()
    model.pick("1")
    model.attachNow(listOf(pic("login.png")))
    assertEquals(listOf("login.png"), model.state.value.attached.map { it.label })
    model.answer()
    assertEquals(
      """{"choice":"1. Round","note":"","attachments":["20261121-101500-1-login.png"]}""",
      board.bodies.single()
    )
    assertTrue(model.state.value.answered)
    assertEquals(emptyList<Attached>(), model.state.value.attached)
  }

  @Test
  fun aPictureAloneIsAnAnswer() = runBlocking {
    val board = PictureBoard()
    val model = model(board)
    model.load()
    model.checkPictures()
    model.attachNow(listOf(pic("a.png"), pic("b.png")))
    model.answer()
    assertEquals(
      """{"choice":"","note":"","attachments":["20261121-101500-1-a.png","20261121-101500-2-b.png"]}""",
      board.bodies.single()
    )
  }

  @Test
  fun anOtherOptionStillNeedsANoteBesideItsPicture() = runBlocking {
    val board = PictureBoard()
    val model = model(board)
    model.load()
    model.checkPictures()
    model.pick("2")
    model.attachNow(listOf(pic("a.png")))
    model.answer()
    assertEquals("Write your answer.", model.state.value.message)
    assertEquals(0, board.bodies.size)
  }

  @Test
  fun aBoardWithoutTheFeatureGetsNoAttachmentsField() = runBlocking {
    val board = PictureBoard(features = """["alerts"]""")
    val model = model(board)
    model.load()
    model.checkPictures()
    model.pick("1")
    model.attachNow(listOf(pic("a.png")))
    model.answer()
    assertEquals("""{"choice":"1. Round","note":""}""", board.bodies.single())
  }

  @Test
  fun aLostConnectionKeepsThePicturesAndTheRetryReadsTheStoredAnswer() = runBlocking {
    val board = PictureBoard()
    board.post = { throw BoardError.Lost }
    val model = model(board)
    model.load()
    model.checkPictures()
    model.pick("1")
    model.attachNow(listOf(pic("a.png")))
    model.answer()
    assertEquals("Not sure d7 was sent. The answer may have been sent.", model.state.value.message)
    assertEquals(1, model.state.value.attached.size)
    board.post = { Raw(409, """{"error":{"code":"conflict","message":"no"}}""") }
    model.answer()
    assertEquals("""["20261121-101500-1-a.png"]""", Regex("""\[.*]""").find(board.bodies.last()!!)!!.value)
    assertEquals(2, board.bodies.size)
    assertEquals("d7 is no longer open.", model.state.value.message)
  }

  @Test
  fun aPictureThatFailsToUploadSaysSoAndIsNotSent() = runBlocking {
    val board = PictureBoard()
    val model = model(board, Pictures(fail = BoardError.Lost))
    model.load()
    model.checkPictures()
    model.attachNow(listOf(pic("a.png")))
    assertEquals("Could not upload a.png.", model.state.value.attachError)
    assertEquals(emptyList<Attached>(), model.state.value.attached)
    assertEquals(emptyList<String>(), model.state.value.uploading)
  }

  @Test
  fun aPictureOverTenMebibytesIsRefusedBeforeItIsRead() = runBlocking {
    val uploads = Pictures()
    val model = model(PictureBoard(), uploads)
    model.attachNow(listOf({ Picked("big.png", MAX_UPLOAD_BYTES + 1) { error("must not be read") } }))
    assertEquals("big.png is over 10 MiB.", model.state.value.attachError)
    assertTrue(uploads.names.isEmpty())
  }

  @Test
  fun aRemovedPictureIsNotSent() = runBlocking {
    val board = PictureBoard()
    val model = model(board)
    model.load()
    model.checkPictures()
    model.pick("1")
    model.attachNow(listOf(pic("a.png"), pic("b.png")))
    model.detach(1)
    model.answer()
    assertEquals(
      """{"choice":"1. Round","note":"","attachments":["20261121-101500-2-b.png"]}""",
      board.bodies.single()
    )
  }

  @Test
  fun aPictureTooBigForMemoryIsOneSentenceAndTheNextOneStillGoesUp() = runBlocking {
    val uploads = Pictures()
    val model = model(PictureBoard(), uploads)
    model.load()
    model.checkPictures()
    model.attachNow(listOf({ Picked("huge.jpg", -1L) { throw OutOfMemoryError() } }, pic("b.png")))
    val state = model.state.value
    assertEquals(listOf("b.png"), state.attached.map { it.label })
    assertEquals(listOf("b.png"), uploads.names.toList())
    assertEquals(emptyList<String>(), state.uploading)
  }

  @Test
  fun aPictureTooBigForMemorySaysSo() = runBlocking {
    val model = model(PictureBoard())
    model.load()
    model.checkPictures()
    model.attachNow(listOf({ Picked("huge.jpg", -1L) { throw OutOfMemoryError() } }))
    assertEquals("Could not read that picture.", model.state.value.attachError)
    assertEquals(emptyList<Attached>(), model.state.value.attached)
  }
}
