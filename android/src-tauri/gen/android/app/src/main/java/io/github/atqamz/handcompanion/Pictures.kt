package io.github.atqamz.handcompanion

import kotlinx.serialization.Serializable

const val MAX_PICTURES = 6

@Serializable data class Picture(val caption: String = "", val path: String)

data class Segment(val text: String = "", val pictures: List<Picture> = emptyList())

private val pictureText = Regex("""^\s*!\[([^\]]*)\]\(([^()]+)\)\s*$""")
private val badEscape = Regex("%(?![0-9A-Fa-f]{2})")

fun pictureLine(line: String): Picture? {
  val m = pictureText.find(line) ?: return null
  val path = m.groupValues[2]
  return if (docPath(path)) Picture(m.groupValues[1].trim(), path) else null
}

private fun docPath(p: String): Boolean {
  if (p.isEmpty() || p != p.trim() || p[0] == '/' || p[0] == '#') return false
  if (p.any { it == '\\' || it == '?' || it == '#' || it < ' ' || it == '\u007f' }) return false
  if (':' in p.substringBefore('/') || badEscape.containsMatchIn(p)) return false
  return p.split('/').none { it.isEmpty() || it == "." || it == ".." }
}

fun pictureSegments(text: String): List<Segment> {
  val out = mutableListOf<Segment>()
  var words = mutableListOf<String>()
  val run = mutableListOf<Picture>()
  var total = 0
  var fenced = false
  fun flushWords() {
    val kept = words.dropWhile { it.isBlank() }.dropLastWhile { it.isBlank() }
    if (kept.isNotEmpty()) out += Segment(text = kept.joinToString("\n"))
    words = mutableListOf()
  }
  fun flushRun() {
    run.chunked(2).forEach { out += Segment(pictures = it) }
    run.clear()
  }
  for (line0 in text.replace("\r\n", "\n").replace("\r", "\n").split("\n")) {
    var line = line0
    if (line.trim().startsWith("```")) fenced = !fenced
    val m = if (fenced) null else pictureText.find(line)
    if (m != null) {
      val picture = pictureLine(line)
      if (picture != null && total < MAX_PICTURES) {
        total++
        if (run.isEmpty()) flushWords()
        run += picture
        continue
      }
      val caption = m.groupValues[1].trim().ifEmpty { m.groupValues[2] }
      line = "[$caption](${m.groupValues[2]})"
    }
    flushRun()
    words += line
  }
  flushRun()
  flushWords()
  return out
}
