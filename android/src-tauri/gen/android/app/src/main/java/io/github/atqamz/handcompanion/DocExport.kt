package io.github.atqamz.handcompanion

import java.io.File
import java.security.MessageDigest
import java.util.UUID

internal object DocExports {
  const val AGE_MILLIS = 24L * 60 * 60 * 1000

  fun fileFor(
    root: File,
    fleet: String,
    path: String,
    name: String,
    nonce: String = UUID.randomUUID().toString()
  ): File {
    val digest =
      MessageDigest.getInstance("SHA-256")
        .digest("$fleet:$path".toByteArray())
        .take(8)
        .joinToString("") { (it.toInt() and 0xff).toString(16).padStart(2, '0') }
    val clean =
      name.substringAfterLast('/')
        .map { ch -> if (ch.isLetterOrDigit() || ch in "._- ") ch else '_' }
        .joinToString("")
        .trim()
        .ifBlank { "file" }
    val safe = if (clean == "." || clean == "..") "file" else clean
    return File(File(File(root, digest), nonce), safe)
  }

  fun sweep(root: File, keep: File?, now: Long, age: Long = AGE_MILLIS) {
    if (!root.isDirectory) return
    val keepPath = keep?.let { runCatching { it.canonicalPath }.getOrNull() }
    root.walkBottomUp().forEach { entry ->
      if (entry == root) return@forEach
      val path = runCatching { entry.canonicalPath }.getOrNull()
      if (entry.isFile) {
        if (path != keepPath && now - entry.lastModified() > age) entry.delete()
      } else if (entry.isDirectory && now - entry.lastModified() > age && entry.listFiles()?.isEmpty() == true) {
        entry.delete()
      }
    }
  }
}
