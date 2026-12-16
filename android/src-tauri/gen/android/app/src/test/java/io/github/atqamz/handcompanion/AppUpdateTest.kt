package io.github.atqamz.handcompanion

import org.junit.Assert.assertEquals
import org.junit.Test

class AppUpdateTest {
  @Test
  fun aVersionIsNewerByNumberAndNeverByText() {
    val table =
      listOf(
        Triple("0.1.1", "0.1.0", true),
        Triple("0.10.0", "0.9.0", true),
        Triple("1.0.0", "0.99.99", true),
        Triple("0.1.0", "0.1.0", false),
        Triple("0.1.0", "0.1.1", false),
        Triple("0.1.1", "0.1.1-debug", false),
        Triple("latest", "0.1.0", false),
        Triple("0.1", "0.1.0", false),
        Triple("0.1.1\nx", "0.1.0", false),
        Triple("99999.0.0", "0.1.0", false)
      )
    for ((latest, installed, newer) in table) {
      assertEquals("$latest over $installed", newer, newerApp(latest, installed))
    }
    assertEquals(false, newerApp(null, "0.1.0"))
  }

  @Test
  fun theNewestHostAnswerWinsAndJunkIsDropped() {
    assertEquals("0.10.0", newestApp(listOf("0.9.0", "0.10.0", "junk", "0.2.0")))
    assertEquals(null, newestApp(listOf("junk")))
    assertEquals(null, newestApp(emptyList()))
  }

  @Test
  fun theReleasePageIsTheTagPage() {
    assertEquals("https://github.com/atqamz/hand/releases/tag/android-v0.1.1", releasePage("0.1.1"))
  }
}
