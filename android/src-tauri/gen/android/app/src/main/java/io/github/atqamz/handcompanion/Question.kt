package io.github.atqamz.handcompanion

private const val FOLD_WORDS = 20

data class Question(
  val lead: List<MdBlock>,
  val warning: List<MdBlock> = emptyList(),
  val rest: List<MdBlock> = emptyList(),
  val pictures: List<MdBlock> = emptyList(),
  val words: Int = 0,
  val amounts: List<String> = emptyList()
) {
  val foldLabel = (listOf("$words more words") + amounts).joinToString(", ")
}

fun splitQuestion(text: String): Question {
  val blocks = markdownWithPictures(text)
  val open = Question(blocks)
  val body = blocks.filter { it !is MdPictures }
  val first = body.indexOfFirst { it !is MdHeading }
  if (body.getOrNull(first) !is MdParagraph || body.none(::bold) || unreadable(text, body)) return open

  val sentences = body.map { block -> (block as? MdParagraph)?.let { Sentences(it) } }
  val whole = BooleanArray(body.size)
  val kept = body.map { mutableSetOf<Int>() }
  body.forEachIndexed { i, block ->
    val own = sentences[i]
    if (own != null) {
      val strong = own.ranges.indices.filter(own::bold)
      strong.forEach { kept[i] += listOf(it, minOf(it + 1, own.ranges.lastIndex)) }
      val label = strong.isNotEmpty() && own.ranges.size == 1 && (words(own.text) <= 3 || !own.ended())
      val opens = own.ranges.lastIndex in kept[i] && own.introduces()
      if ((label || opens) && i < body.lastIndex) whole[i + 1] = true
    } else if (bold(block)) {
      whole[i] = true
      sentences.getOrNull(i - 1)?.let { if (it.introduces()) kept[i - 1] += it.ranges.lastIndex }
      if (block is MdHeading && i < body.lastIndex) whole[i + 1] = true
    }
  }

  val leads = !whole[first] && 0 !in kept[first]
  val lead = if (leads) body.take(first) + sentences[first]!!.paragraph(setOf(0)) else emptyList()
  val warning = mutableListOf<MdBlock>()
  val rest = mutableListOf<MdBlock>()
  body.forEachIndexed { i, block ->
    val own = sentences[i]
    when {
      leads && i < first -> Unit
      whole[i] -> warning += block
      own == null -> rest += block
      else -> {
        val taken = if (leads && i == first) setOf(0) else emptySet()
        val hidden = own.ranges.indices.toSet() - kept[i] - taken
        if (kept[i].isNotEmpty()) warning += own.paragraph(kept[i])
        if (hidden.isNotEmpty()) rest += own.paragraph(hidden)
      }
    }
  }

  val hidden = rest.sumOf { words(plain(it)) }
  if (hidden < FOLD_WORDS) return open
  val amounts = rest.flatMap { block -> MONEY.findAll(plain(block)).map { it.value }.toList() }.distinct()
  return Question(lead, warning, rest, blocks.filterIsInstance<MdPictures>(), hidden, amounts)
}

private class Sentences(paragraph: MdParagraph) {
  private val spans =
    paragraph.lines.flatMapIndexed { i, line -> if (i == 0) line else listOf(MdText("\n")) + line }
  val text = spans.joinToString("") { plain(it) }
  val ranges: List<IntRange> = sentenceRanges(spans.joinToString("") { masked(it) })
  private val strong = strongRanges(spans, 0)

  fun bold(i: Int) = strong.any { it.first <= ranges[i].last && it.last >= ranges[i].first }

  fun ended() = text.trimEnd().trimEnd(*CLOSERS).lastOrNull()?.let { it in ".!?…" } == true

  fun introduces() = text.trimEnd().endsWith(':')

  fun paragraph(picked: Set<Int>): MdParagraph {
    val runs = mutableListOf<IntRange>()
    var previous = -2
    for (i in picked.sorted()) {
      if (i == previous + 1) runs[runs.lastIndex] = runs.last().first..ranges[i].last
      else runs += ranges[i]
      previous = i
    }
    val line =
      runs.flatMapIndexed { i, run ->
        val cut = cut(spans, run.first, run.last + 1)
        if (i == 0) cut else listOf(MdText(" ")) + cut
      }
    return MdParagraph(listOf(line))
  }
}

private val CLOSERS = charArrayOf(')', ']', '"', '\'', '”', '’')
private val BOUNDARY = Regex("""[.!?…]+[)\]"'”’]*(\s+)(?=[(\["'“‘]*[\p{Lu}\p{N}])""")
private val ABBREVIATIONS =
  setOf(
    "e.g", "i.e", "etc", "vs", "cf", "approx", "ca", "incl", "excl", "resp", "no", "nr", "fig",
    "mr", "mrs", "ms", "dr", "prof", "st", "jan", "feb", "mar", "apr", "jun", "jul", "aug",
    "sep", "sept", "oct", "nov", "dec"
  )

private fun sentenceRanges(text: String): List<IntRange> {
  val out = mutableListOf<IntRange>()
  var start = 0
  for (match in BOUNDARY.findAll(text)) {
    val gap = match.groups[1]!!.range
    val before = text.substring(0, match.range.first).takeLastWhile { it.isLetter() || it == '.' }
    if (text[match.range.first] == '.' && (before.length == 1 || before.lowercase() in ABBREVIATIONS)) continue
    out += start until gap.first
    start = gap.last + 1
  }
  val end = text.trimEnd().length
  if (start < end || out.isEmpty()) out += start until end
  return out
}

private fun cut(spans: List<MdInline>, from: Int, to: Int): List<MdInline> {
  var at = 0
  return spans.mapNotNull { span ->
    val start = at
    at += plain(span).length
    val a = maxOf(from - start, 0)
    val b = minOf(to, at) - start
    if (a >= b) return@mapNotNull null
    when (span) {
      is MdText -> MdText(span.text.substring(a, b))
      is MdStrong -> MdStrong(cut(span.children, a, b))
      is MdEm -> MdEm(cut(span.children, a, b))
      is MdStrike -> MdStrike(cut(span.children, a, b))
      is MdLink -> MdLink(span.url, cut(span.children, a, b))
      is MdCode, is MdRef, is MdPath -> span
    }
  }
}

private fun strongRanges(spans: List<MdInline>, from: Int): List<IntRange> {
  var at = from
  return spans.flatMap { span ->
    val start = at
    at += plain(span).length
    if (span is MdStrong) listOf(start until at) else strongRanges(children(span), start)
  }
}

private fun children(span: MdInline): List<MdInline> =
  when (span) {
    is MdStrong -> span.children
    is MdEm -> span.children
    is MdStrike -> span.children
    is MdLink -> span.children
    is MdPath -> span.children
    is MdText, is MdCode, is MdRef -> emptyList()
  }

private fun plain(span: MdInline): String =
  when (span) {
    is MdText -> span.text
    is MdCode -> span.text
    is MdRef -> span.ref
    else -> children(span).joinToString("") { plain(it) }
  }

private fun masked(span: MdInline): String =
  when (span) {
    is MdText -> span.text
    is MdCode, is MdRef, is MdPath -> "X".repeat(plain(span).length)
    else -> children(span).joinToString("") { masked(it) }
  }

private fun lines(block: MdBlock): List<List<MdInline>> =
  when (block) {
    is MdParagraph -> block.lines
    is MdHeading -> listOf(block.text)
    is MdQuote -> block.blocks.flatMap(::lines)
    is MdList -> block.items.flatMap { item -> listOf(item.lead) + item.blocks.flatMap(::lines) }
    is MdTable -> block.head + block.rows.flatten()
    is MdCodeBlock, is MdRule, is MdPictures, is MdFigure -> emptyList()
  }

private val SHELL_ARGUMENT = Regex("""\$\d(?![\d.,])""")

private fun plain(line: List<MdInline>) = line.joinToString("") { plain(it) }

private fun plain(block: MdBlock): String =
  when (block) {
    is MdCodeBlock -> block.text.replace(SHELL_ARGUMENT, "argument")
    is MdQuote -> block.blocks.joinToString("\n") { plain(it) }
    is MdList ->
      block.items.joinToString("\n") { item ->
        (listOf(plain(item.lead)) + item.blocks.map { plain(it) }).joinToString("\n")
      }
    else -> lines(block).joinToString("\n") { plain(it) }
  }

private fun bold(block: MdBlock) = lines(block).any { strongRanges(it, 0).isNotEmpty() }

private val WHITESPACE = Regex("""\s+""")

private fun words(text: String) = text.split(WHITESPACE).count { word -> word.any(Char::isLetterOrDigit) }

private val CODE = Regex("""(?s)```.*?```|~~~.*?~~~|`[^`\n]*`""")
private val UNDERSCORE_BOLD = Regex("""(?<![\p{L}\p{N}_])__(?=[^\s_])""")

private fun unreadable(text: String, blocks: List<MdBlock>): Boolean {
  var fence = ""
  for (line in text.lines()) {
    if (fence.isEmpty()) fence = opensFence(line) else if (closesFence(line, fence)) fence = ""
  }
  return fence.isNotEmpty() ||
    UNDERSCORE_BOLD.containsMatchIn(text.replace(CODE, "")) ||
    blocks.any { block -> lines(block).any { line -> "**" in line.joinToString("") { masked(it) } } }
}

private const val SPACE = """[\s\u00a0\u202f]?"""
private const val NUMBER = """\d(?:[\d.,]*\d)?(?:$SPACE(?:thousand|million|billion|bn|k|m)(?![\p{L}\p{N}]))?"""
private const val CURRENCY = "EUR|USD|IDR|GBP|CHF|JPY|SGD|AUD|CAD"
private val MONEY =
  Regex(
    """(?<![\p{L}\p{N}])(?:(?:$CURRENCY|Rp\.?|US\$|[€$£¥])$SPACE$NUMBER""" +
      """|$NUMBER$SPACE(?:€|(?:$CURRENCY|euros?|dollars?|pounds|rupiah)(?![\p{L}\p{N}])))"""
  )
