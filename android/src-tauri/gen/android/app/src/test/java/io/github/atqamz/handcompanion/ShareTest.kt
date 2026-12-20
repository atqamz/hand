package io.github.atqamz.handcompanion

import android.content.Intent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

private fun fleets(vararg rows: FleetRow, loaded: Boolean = true) =
  FleetsState(hosts = listOf(HostGroup("e", "h", "host", rows.toList())), loaded = loaded)

class ShareTest {
  @Test
  fun aShareOfPicturesTextOrBothIsTaken() {
    assertEquals(listOf("a", "b"), sharedOf(Intent.ACTION_SEND_MULTIPLE, listOf("a", "b"), null)!!.streams)
    assertEquals("a link", sharedOf(Intent.ACTION_SEND, emptyList<String>(), "  a link ")!!.text)
    val both = sharedOf(Intent.ACTION_SEND, listOf("a"), "look")!!
    assertEquals(1, both.streams.size)
    assertEquals("look", both.text)
  }

  @Test
  fun anEmptyShareOrAnotherActionIsNotTaken() {
    assertNull(sharedOf(Intent.ACTION_SEND, emptyList<String>(), "  "))
    assertNull(sharedOf(Intent.ACTION_VIEW, listOf("a"), "x"))
    assertNull(sharedOf(null, listOf("a"), "x"))
  }

  @Test
  fun theFleetListDecidesWhereAShareGoes() {
    val a = FleetRow("f1", "atlas")
    val b = FleetRow("f2", "borealis")
    assertEquals(SharePlan.Wait, sharePlan(fleets(a, loaded = false)))
    assertEquals(SharePlan.Nowhere, sharePlan(fleets()))
    assertEquals(SharePlan.To("f1"), sharePlan(fleets(a)))
    assertEquals(SharePlan.Ask, sharePlan(fleets(a, b)))
  }

  @Test
  fun aFleetThatIsNotPairedOrNotReadableIsNeverOffered() {
    val a = FleetRow("f1", "atlas")
    val gone = FleetRow("f2", "old", paired = false)
    val bad = FleetRow("f3", "broken", unreadable = true)
    assertEquals(SharePlan.To("f1"), sharePlan(fleets(a, gone, bad)))
    assertEquals(listOf("f1"), sharableFleets(fleets(a, gone, bad)).map { it.id })
    assertEquals(SharePlan.Nowhere, sharePlan(fleets(gone, bad)))
  }

  @Test
  fun theChoiceNamesWhatIsShared() {
    assertEquals("1 file", shareSummary(1, false))
    assertEquals("3 files and text", shareSummary(3, true))
    assertEquals("text", shareSummary(0, true))
  }
}
