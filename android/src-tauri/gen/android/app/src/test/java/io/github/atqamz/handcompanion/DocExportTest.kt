package io.github.atqamz.handcompanion

import java.io.File
import java.nio.file.Files
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

private const val EXPORT_FLEET = "f000000000007"

class DocExportTest {
  @Test
  fun twoExportsOfTheSameFileGetDifferentPaths() {
    val root = Files.createTempDirectory("hand-export-").toFile()
    try {
      val first = DocExports.fileFor(root, EXPORT_FLEET, "reports/flow.bin", "flow.bin")
      val second = DocExports.fileFor(root, EXPORT_FLEET, "reports/flow.bin", "flow.bin")
      assertNotEquals(first, second)
      assertEquals("flow.bin", first.name)
      assertEquals("flow.bin", second.name)
      assertTrue(first.canonicalPath.startsWith(root.canonicalPath + File.separator))
      assertTrue(second.canonicalPath.startsWith(root.canonicalPath + File.separator))
      assertNotEquals(first.parentFile, second.parentFile)
    } finally {
      root.deleteRecursively()
    }
  }

  @Test
  fun exportNamesStayInsideTheExportRoot() {
    val root = Files.createTempDirectory("hand-export-").toFile()
    try {
      assertEquals("file", DocExports.fileFor(root, EXPORT_FLEET, "a/b", "..").name)
      assertEquals("a_b.txt", DocExports.fileFor(root, EXPORT_FLEET, "a/b", "a\\b.txt").name)
      assertEquals("photo.png", DocExports.fileFor(root, EXPORT_FLEET, "a/b", "dir/photo.png").name)
    } finally {
      root.deleteRecursively()
    }
  }

  @Test
  fun sweepingRemovesOldExportsThroughoutTheTreeButKeepsTheCurrentOne() {
    val root = Files.createTempDirectory("hand-export-").toFile()
    val now = 10_000_000_000L
    try {
      val current = DocExports.fileFor(root, EXPORT_FLEET, "reports/flow.bin", "flow.bin")
      current.parentFile!!.mkdirs()
      current.writeText("current")
      current.setLastModified(now - 10)
      val digestDir = current.parentFile!!.parentFile!!
      val oldInDigest = File(digestDir, "old.bin").apply { writeText("old"); setLastModified(now - DocExports.AGE_MILLIS - 1) }
      val oldNested = File(File(digestDir, "old-export"), "old.bin").apply {
        parentFile?.mkdirs()
        writeText("old")
        setLastModified(now - DocExports.AGE_MILLIS - 1)
      }
      val oldOther = File(File(root, "another-digest/old-export"), "old.bin").apply {
        parentFile?.mkdirs()
        writeText("old")
        setLastModified(now - DocExports.AGE_MILLIS - 1)
      }
      val recentOther = File(File(root, "another-digest/recent"), "recent.bin").apply {
        parentFile?.mkdirs()
        writeText("recent")
        setLastModified(now - 100)
      }
      val oldEmpty = File(root, "old-empty").apply { mkdirs(); setLastModified(now - DocExports.AGE_MILLIS - 1) }
      DocExports.sweep(root, keep = current, now = now)
      assertTrue(current.exists())
      assertEquals("current", current.readText())
      assertFalse(oldInDigest.exists())
      assertFalse(oldNested.exists())
      assertFalse(oldOther.exists())
      assertFalse(oldEmpty.exists())
      assertTrue(recentOther.exists())
    } finally {
      root.deleteRecursively()
    }
  }
}
