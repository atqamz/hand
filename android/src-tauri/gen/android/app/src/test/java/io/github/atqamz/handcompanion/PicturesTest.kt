package io.github.atqamz.handcompanion

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

private val CASES =
  Json.parseToJsonElement(File("../../../../../docs/picture-vectors.json").readText())
    .jsonObject
    .getValue("cases")
    .jsonArray
    .map { it.jsonObject }

private fun JsonObject.text(key: String) = getValue(key).jsonPrimitive.content

private fun JsonObject.picture() =
  Picture(text("caption"), text("path"))

private fun JsonObject.options() =
  (this["options"]?.jsonArray ?: emptyList()).map {
    val option = it.jsonObject
    ChoiceOption(
      option.text("key"),
      option.text("key"),
      value = option.text("key"),
      picture = option["picture"]?.jsonObject?.picture()
    )
  }

private fun JsonObject.segments() =
  getValue("segments").jsonArray.map {
    val segment = it.jsonObject
    Segment(
      segment["text"]?.jsonPrimitive?.content.orEmpty(),
      (segment["pictures"]?.jsonArray ?: emptyList()).map { p -> p.jsonObject.picture() }
    )
  }

class PicturesTest {
  @Test
  fun everySharedVectorDrawsTheSameBlocksAsTheBoardAndDesktop() {
    assertTrue(CASES.isNotEmpty())
    for (case in CASES) {
      assertEquals(
        case.text("name"),
        case.segments(),
        pictureSegments(prose(case.text("body"), case.options()))
      )
    }
  }

  @Test
  fun aPictureMarkdownBlockIsNotAParagraph() {
    val blocks = markdownWithPictures("Look\n\n![a](reports/a.png)\n![b](reports/b.png)\n\nDone")
    assertEquals(
      listOf("MdParagraph", "MdPictures", "MdParagraph"),
      blocks.map { it::class.simpleName }
    )
    assertEquals(2, (blocks[1] as MdPictures).pictures.size)
  }

  @Test
  fun aPictureAnswerOptionComesFromTheApi() {
    val options =
      boardJson
        .decodeFromString(
          DecisionDetail.serializer(),
          """{"decision":{"status":"open","headline":"h"},"task":{"ref":"t1","title":"t"},"body":"b","options":[{"key":"A","label":"Keep","value":"A. Keep","picture":{"caption":"Keep","path":"reports/t1/a.png"}},{"key":"B","label":"Dark","value":"B. Dark"}]}"""
        )
        .options
    assertEquals(Picture("Keep", "reports/t1/a.png"), options[0].picture)
    assertEquals(null, options[1].picture)
  }

  @Test
  fun aThirtySixMegapixelPictureIsSampledDown() {
    assertTrue(36_000_000L < MAX_SOURCE_PIXELS)
    val size = sampleSize(6000, 6000)
    assertTrue(size > 1)
    assertTrue((6000L / size) * (6000L / size) <= MAX_PIXELS)
  }
}
