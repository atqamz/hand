package io.github.atqamz.handcompanion

import java.net.URLDecoder
import kotlinx.serialization.Serializable

const val MAX_PICTURES = 6

@Serializable data class Picture(val caption: String = "", val path: String)

data class Segment(val text: String = "", val pictures: List<Picture> = emptyList())

private val pictureText = Regex("""^\s*!\[([^\]]*)\]\(([^()]+)\)\s*$""")
private val badEscape = Regex("%(?![0-9A-Fa-f]{2})")

private fun localPath(dest: String): String? {
  val raw = dest.substringBefore('#').substringBefore('?')
  if (raw.startsWith("/") || ':' in raw.substringBefore('/') || badEscape.containsMatchIn(raw)) return null
  val path = URLDecoder.decode(raw.replace("+", "%2B"), "UTF-8")
  if (path.isEmpty() || path.startsWith("/") || path.any { it == '\\' || it.isISOControl() }) return null
  return path
}

private fun within(path: String): String? {
  val kept = ArrayDeque<String>()
  for (part in path.split('/')) {
    when (part) {
      "", "." -> Unit
      ".." -> kept.removeLastOrNull() ?: return null
      else -> kept.addLast(part)
    }
  }
  return kept.joinToString("/").ifEmpty { null }
}

internal fun pictureCandidates(folder: String, dest: String): List<String> {
  val path = localPath(dest) ?: return emptyList()
  return listOfNotNull(within("$folder/$path"), within(path)).distinct()
}

internal fun pictureName(dest: String): String {
  val bare = dest.substringBefore('#').substringBefore('?').trimEnd('/')
  return bare.substringAfterLast('/').ifEmpty { dest }
}

internal fun isPictureFile(dest: String) = localPath(dest)?.let(pictureFile::containsMatchIn) == true

private val pictureFile = Regex("""\.(png|jpe?g|gif|webp|bmp|svg)$""", RegexOption.IGNORE_CASE)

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
  var fence = ""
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
    val t = line.trimStart()
    if (fence.isEmpty()) {
      fence = opensFence(t)
    } else if (closesFence(t, fence)) {
      fence = ""
    }
    val m = if (fence.isNotEmpty()) null else pictureText.find(line)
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
