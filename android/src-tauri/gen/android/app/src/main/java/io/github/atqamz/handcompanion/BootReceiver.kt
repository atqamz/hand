package io.github.atqamz.handcompanion

import android.Manifest
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.content.ContextCompat
import kotlin.concurrent.thread

fun restartsAlerts(action: String?, paired: Boolean, allowed: Boolean): Boolean =
  (action == Intent.ACTION_BOOT_COMPLETED || action == Intent.ACTION_MY_PACKAGE_REPLACED) &&
    alertStep(paired, allowed, true) == AlertStep.Start

class BootReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    val action = intent.action
    val pending = goAsync()
    val app = context.applicationContext
    thread(name = "hand-boot") {
      try {
        val allowed =
          Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU ||
            ContextCompat.checkSelfPermission(app, Manifest.permission.POST_NOTIFICATIONS) ==
              PackageManager.PERMISSION_GRANTED
        val paired = Core.start(app) == null && Core.paired()
        if (restartsAlerts(action, paired, allowed)) AlertService.start(app)
      } finally {
        pending.finish()
      }
    }
  }
}
