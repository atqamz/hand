package io.github.atqamz.handcompanion

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

class PollReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) =
    when (intent.action) {
      AlertService.ACTION_GRACE -> AlertService.graceAlarm(context)
      AlertService.ACTION_WATCHDOG -> AlertService.watchdogAlarm(context)
      else -> AlertService.alarm(context)
    }
}
