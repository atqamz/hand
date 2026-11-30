package io.github.atqamz.handcompanion

internal data class Named(val id: String, val name: String)

internal fun fnv32a(text: String): UInt {
  var hash = 0x811C9DC5u
  for (byte in text.toByteArray()) hash = (hash xor (byte.toUInt() and 0xFFu)) * 0x01000193u
  return hash
}

internal fun stateWord(state: String) = state.ifEmpty { HandTokenWords.stateEmpty }

internal fun needWord(kind: String) =
  HandTokenWords.need[kind] ?: kind.replace('_', ' ').let {
    if (it.isNotEmpty() && it[0] in 'a'..'z') it[0].uppercaseChar() + it.substring(1) else it
  }

internal fun needRef(need: Need): String =
  HandTokenWords.needRef
    .firstNotNullOfOrNull { key ->
      when (key) {
        "decision" -> need.decision
        "report" -> need.report
        "attempt" -> need.attempt
        "task" -> need.task
        else -> null
      }?.takeIf(String::isNotEmpty)
    }
    .orEmpty()

private val WIDE_SCRIPTS =
  setOf(
    Character.UnicodeScript.HAN,
    Character.UnicodeScript.HIRAGANA,
    Character.UnicodeScript.KATAKANA,
    Character.UnicodeScript.HANGUL
  )

private fun codePointsOf(text: String): List<Int> {
  val out = mutableListOf<Int>()
  var at = 0
  while (at < text.length) {
    val cp = text.codePointAt(at)
    out += cp
    at += Character.charCount(cp)
  }
  return out
}

private fun byCodePoint(a: String, b: String): Int {
  val x = codePointsOf(a)
  val y = codePointsOf(b)
  for (i in 0 until minOf(x.size, y.size)) if (x[i] != y[i]) return x[i].compareTo(y[i])
  return x.size.compareTo(y.size)
}

private fun textOf(cp: Int) = String(Character.toChars(cp))

private fun upper(cp: Int) = Character.toUpperCase(cp)

private fun alphanumeric(cp: Int) = Character.isLetter(cp) || Character.isDigit(cp)

private fun wide(cp: Int) = Character.UnicodeScript.of(cp) in WIDE_SCRIPTS

private fun monoBase(name: String, id: String): String {
  val words = mutableListOf<Int>()
  val letters = mutableListOf<Int>()
  var word = mutableListOf<Int>()
  fun flush() {
    if (word.isEmpty()) return
    words += upper(word[0])
    word.mapTo(letters, ::upper)
    word = mutableListOf()
  }
  for (cp in codePointsOf(name)) if (alphanumeric(cp)) word += cp else flush()
  flush()
  val pick = (if (words.size > 1) words else letters).toMutableList()
  if (pick.isNotEmpty() && wide(pick[0])) return textOf(pick[0])
  for (cp in codePointsOf(id).map(::upper)) {
    if (pick.size >= 2) break
    if (alphanumeric(cp)) pick += cp
  }
  while (pick.size < 2) pick += HandTokenWords.monoUnknown.code
  return textOf(pick[0]) + textOf(pick[1])
}

internal fun monograms(fleets: List<Named>): Map<String, String> {
  val bases = LinkedHashMap<String, String>()
  val count = HashMap<String, Int>()
  for (fleet in fleets) {
    if (fleet.id in bases) continue
    val base = monoBase(fleet.name, fleet.id)
    bases[fleet.id] = base
    count[base] = (count[base] ?: 0) + 1
  }
  val out = HashMap<String, String>()
  val taken = HashSet<String>()
  val clash = mutableListOf<String>()
  for ((id, base) in bases) {
    if (count[base] == 1) {
      out[id] = base
      taken += base
    } else {
      clash += id
    }
  }
  clash.sortWith(::byCodePoint)
  val alphabet = HandTokenWords.monoAlphabet
  for (id in clash) {
    val head = textOf(codePointsOf(bases.getValue(id))[0])
    val start = (fnv32a(id) % alphabet.length.toUInt()).toInt()
    out[id] = head + alphabet[start]
    for (i in alphabet.indices) {
      val mark = head + alphabet[(start + i) % alphabet.length]
      if (mark !in taken) {
        out[id] = mark
        taken += mark
        break
      }
    }
  }
  return out
}
