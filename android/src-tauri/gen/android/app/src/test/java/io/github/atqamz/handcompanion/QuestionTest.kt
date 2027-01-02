package io.github.atqamz.handcompanion

import org.junit.Assert.assertEquals
import org.junit.Test

private const val FIRST = "The payment page charged 38 bookings twice."
private const val MORE =
  "Support has had four messages so far and all of them are polite. " +
    "The page is fixed now and no new booking is charged twice since this morning."

private data class Split(
  val name: String,
  val text: String,
  val lead: String,
  val warning: String,
  val rest: String,
  val amounts: List<String> = emptyList()
)

private fun read(blocks: List<MdBlock>): String = blocks.joinToString(" / ") { read(it) }

private fun read(block: MdBlock): String =
  when (block) {
    is MdParagraph -> block.lines.joinToString(" ") { read(*it.toTypedArray()) }
    is MdList -> "list " + block.items.joinToString("; ") { read(*it.lead.toTypedArray()) }
    is MdCodeBlock -> "code"
    is MdQuote -> "quote"
    is MdPictures -> "picture"
    else -> block.toString()
  }

private fun read(vararg spans: MdInline): String =
  spans.joinToString("") {
    when (it) {
      is MdText -> it.text
      is MdStrong -> "*" + read(*it.children.toTypedArray()) + "*"
      is MdCode -> "`" + it.text + "`"
      is MdRef -> it.ref
      else -> it.toString()
    }
  }

class QuestionTest {
  @Test
  fun theFirstSentenceAndEveryBoldOneStayOutOfTheFold() {
    listOf(
      Split(
        "bold in the first sentence",
        "**A refund cannot be undone.** I can start today. $MORE",
        "",
        "*A refund cannot be undone.* I can start today.",
        MORE
      ),
      Split(
        "bold later",
        "$FIRST $MORE\n\n**A refund cannot be undone.** I do a dry run first. It costs EUR 412 in fees.",
        FIRST,
        "*A refund cannot be undone.* I do a dry run first.",
        "$MORE / It costs EUR 412 in fees.",
        listOf("EUR 412")
      ),
      Split(
        "a list behind a bold colon",
        "$FIRST\n\n$MORE\n\nThese steps **cannot be undone**:\n\n- refunding all\n- closing the batch",
        FIRST,
        "These steps *cannot be undone*: / list refunding all; closing the batch",
        MORE
      ),
      Split(
        "a bold list item",
        "$FIRST $MORE\n\nThe steps:\n\n- refund\n- **never** refund twice",
        FIRST,
        "The steps: / list refund; *never* refund twice",
        MORE
      ),
      Split(
        "a code block",
        "$FIRST $MORE\n\n```\n**not bold** EUR 5\nawk '{print \$1}'\n```\n\nThen **stop**.",
        FIRST,
        "Then *stop*.",
        "$MORE / code",
        listOf("EUR 5")
      ),
      Split(
        "code inside a quote",
        "$FIRST $MORE\n\n> ```\n> pay EUR 7\n> ```\n\nThen **stop**.",
        FIRST,
        "Then *stop*.",
        "$MORE / quote",
        listOf("EUR 7")
      ),
      Split(
        "a picture",
        "$FIRST $MORE\n\n![chart](shots/a.png)\n\n**Stop** if the chart is wrong.",
        FIRST,
        "*Stop* if the chart is wrong.",
        MORE
      ),
      Split(
        "abbreviations",
        "The fee hits some cards, e.g. Visa, and J. Doe vs. Others. $MORE **No undo.**",
        "The fee hits some cards, e.g. Visa, and J. Doe vs. Others.",
        "*No undo.*",
        MORE
      ),
      Split(
        "amounts of money in the fold",
        "$FIRST $MORE We owe Rp 1.500.000 and €12, then 40 euros and EUR 12 million, not 38 bookings. **No undo.**",
        FIRST,
        "*No undo.*",
        "$MORE We owe Rp 1.500.000 and €12, then 40 euros and EUR 12 million, not 38 bookings.",
        listOf("Rp 1.500.000", "€12", "40 euros", "EUR 12 million")
      )
    ).forEach {
      val split = splitQuestion(it.text)
      assertEquals(it.name, it.lead, read(split.lead))
      assertEquals(it.name, it.warning, read(split.warning))
      assertEquals(it.name, it.rest, read(split.rest))
      assertEquals(it.name, it.amounts, split.amounts)
    }
    assertEquals("picture", read(splitQuestion("$FIRST $MORE\n\n![a](a.png)\n\n**Stop.**").pictures))
  }

  @Test
  fun aTextItCannotFoldSafelyStaysWhole() {
    listOf(
      "no bold" to "$FIRST $MORE $MORE",
      "short" to "Two bookings. **No undo.** Pick one.",
      "a long text without a full stop" to "the copy **cannot be stopped** " + "and it keeps going ".repeat(30),
      "bold across a line break" to "$FIRST $MORE\n\n**A refund cannot\nbe undone.**",
      "underscore bold" to "$FIRST $MORE\n\n__A refund cannot be undone.__ **Really.**",
      "an open code fence" to "$FIRST $MORE\n\n**Stop.**\n\n```\n$MORE",
      "a list first" to "- one\n- **two**\n\n$MORE"
    ).forEach { (name, text) ->
      assertEquals(name, Question(markdownWithPictures(text)), splitQuestion(text))
    }
  }
}
