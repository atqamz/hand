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
  fun aPictureLineInATildeFenceStaysText() {
    val line = "![a](a.png)"
    val cases =
      mapOf(
        "backticks" to ("```\n$line\n```" to 0),
        "tildes" to ("~~~\n$line\n~~~" to 0),
        "tildes with an info string" to ("~~~ md `x`\n$line\n~~~" to 0),
        "after tildes close" to ("~~~\ncode\n~~~\n$line" to 1),
        "backticks inside tildes" to ("~~~\n```\n$line\n~~~" to 0),
        "a shorter run does not close" to ("````\n```\n$line\n````" to 0),
        "an info string does not close" to ("```\n```go\n$line\n```" to 0),
        "inline code does not open" to ("```a``` b\n$line" to 1),
        "two characters do not open" to ("~~\n$line" to 1),
        "a longer run closes" to ("```\n`````\n$line" to 1)
      )
    for ((name, row) in cases) {
      val (body, want) = row
      assertEquals(name, want, pictureSegments(body).sumOf { it.pictures.size })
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
  fun aDocumentPictureResolvesAsInHandDesktop() {
    val cases =
      mapOf(
        "shots/a.png" to listOf("reports/t1/shots/a.png", "shots/a.png"),
        "./a.png" to listOf("reports/t1/a.png", "a.png"),
        "../t9/a.png" to listOf("reports/t9/a.png"),
        "../../a.png" to listOf("a.png"),
        "../../../a.png" to emptyList(),
        "a%20b+c.png?raw=0#top" to listOf("reports/t1/a b+c.png", "a b+c.png"),
        "%2e%2e/%2e%2e/%2e%2e/a.png" to emptyList(),
        "https://example.test/a.png" to emptyList(),
        "//example.test/a.png" to emptyList(),
        "/a.png" to emptyList(),
        "%2Fa.png" to emptyList(),
        "file:a.png" to emptyList(),
        "a%5Cb.png" to emptyList(),
        "a%00.png" to emptyList(),
        "a%zz.png" to emptyList(),
        "#top" to emptyList()
      )
    cases.forEach { (dest, paths) -> assertEquals(dest, paths, pictureCandidates("reports/t1", dest)) }
    assertEquals(listOf("a.png"), pictureCandidates("", "a.png"))
  }

  @Test
  fun aDocumentDrawsAPictureAloneOnItsLineAndLinksTheOthers() {
    fun drawn(blocks: List<MdBlock>): List<String> =
      blocks.flatMap {
        when (it) {
          is MdFigure -> listOf(it.written)
          is MdQuote -> drawn(it.blocks)
          is MdList -> it.items.flatMap { item -> drawn(item.blocks) }
          else -> emptyList()
        }
      }
    val source =
      listOf(
        "Text before",
        "![a](<with space.png>)",
        "![b](b.png \"title\")\\",
        "> ![c](c.png)",
        "- ![d](d(1).png)",
        "- [x] ![e](e.png)",
        "1. step",
        "   ![f](f.png)",
        "# ![g](g.png)",
        "see ![h](h.png) here",
        "",
        "| ![i](i.png) |",
        "| --- |",
        "",
        "[![j](j.png)](https://example.test/page)",
        "`![k](k.png)`",
        "```",
        "![l](l.png)",
        "```"
      )
    val read = markdownDocument(source.joinToString("\n"), "reports/t1/audit.md")
    assertEquals(
      listOf("with space.png", "b.png", "c.png", "d(1).png", "e.png", "f.png"),
      drawn(read.blocks)
    )
    assertEquals(setOf("reports/t1/g.png", "reports/t1/h.png", "reports/t1/i.png"), read.links.keys)
    assertEquals(emptyList<String>(), drawn(markdown(source.joinToString("\n"))))
  }

  @Test
  fun aVeryLongPictureAddressIsReadWithoutOverflowingTheStack() {
    val long = "![a](data:image/png;base64," + "A".repeat(200_000) + ")"
    assertEquals(1, markdownDocument(long, "reports/a.md").blocks.size)
  }

  @Test
  fun aThirtySixMegapixelPictureIsSampledDown() {
    assertTrue(36_000_000L < MAX_SOURCE_PIXELS)
    val size = sampleSize(6000, 6000)
    assertTrue(size > 1)
    assertTrue((6000L / size) * (6000L / size) <= MAX_PIXELS)
  }
}
