package io.github.atqamz.handcompanion

import android.content.Intent
import org.junit.Assert.assertEquals
import org.junit.Test

class BootReceiverTest {
  @Test
  fun aRebootOrAnUpdateStartsTheServiceOnlyForAPairedPhoneThatMayNotify() {
    for (action in listOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED)) {
      assertEquals(true, restartsAlerts(action, paired = true, allowed = true))
      assertEquals(false, restartsAlerts(action, paired = true, allowed = false))
      assertEquals(false, restartsAlerts(action, paired = false, allowed = true))
      assertEquals(false, restartsAlerts(action, paired = false, allowed = false))
    }
  }

  @Test
  fun anyOtherBroadcastStartsNothing() {
    for (action in listOf(null, Intent.ACTION_USER_PRESENT, "io.github.atqamz.handcompanion.GRACE")) {
      assertEquals(false, restartsAlerts(action, paired = true, allowed = true))
    }
  }
}
