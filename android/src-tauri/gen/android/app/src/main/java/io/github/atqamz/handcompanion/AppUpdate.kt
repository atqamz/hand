package io.github.atqamz.handcompanion

private const val RELEASE_PAGE = "https://github.com/atqamz/hand/releases/tag/android-v"
private val VERSION = Regex("""(\d{1,4})\.(\d{1,3})\.(\d{1,3})""")

private fun parts(version: String) = VERSION.matchEntire(version)?.destructured?.toList()?.map(String::toInt)

private val order = Comparator<List<Int>> { a, b -> a.zip(b).firstNotNullOfOrNull { (x, y) -> x.compareTo(y).takeIf { it != 0 } } ?: 0 }

fun newestApp(versions: Collection<String>): String? =
  versions.mapNotNull { v -> parts(v)?.let { v to it } }.maxWithOrNull { a, b -> order.compare(a.second, b.second) }?.first

fun newerApp(latest: String?, installed: String): Boolean {
  val have = parts(installed) ?: return false
  val want = latest?.let(::parts) ?: return false
  return order.compare(want, have) > 0
}

fun releasePage(version: String) = RELEASE_PAGE + version
