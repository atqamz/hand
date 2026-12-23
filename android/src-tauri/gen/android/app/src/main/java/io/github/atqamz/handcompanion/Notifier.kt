package io.github.atqamz.handcompanion

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat

object Notifier {
  const val SERVICE_ID = 1
  private const val NOTICE_ID = 2

  fun ensureChannels(context: Context) {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
    val manager = context.getSystemService(NotificationManager::class.java)
    manager.createNotificationChannels(
      channelSpecs.map { NotificationChannel(it.id, it.name, it.importance) }
    )
  }

  fun permanent(context: Context, line: String? = null): Notification =
    NotificationCompat.Builder(context, Channels.SERVICE)
      .setSmallIcon(R.drawable.ic_stat)
      .setContentTitle("Hand is watching for alerts")
      .setContentText(line)
      .setOngoing(true)
      .setContentIntent(open(context, null))
      .build()

  fun refreshPermanent(context: Context, line: String?) {
    context.getSystemService(NotificationManager::class.java)
      .notify(SERVICE_ID, permanent(context, line))
  }

  fun post(context: Context, spec: NoticeSpec): Boolean {
    val manager = context.getSystemService(NotificationManager::class.java)
    return deliver(manager.areNotificationsEnabled()) {
      ensureChannels(context)
      manager.notify(spec.tag, NOTICE_ID, notification(context, spec))
    }
  }

  fun cancel(context: Context, tag: String) {
    context.getSystemService(NotificationManager::class.java).cancel(tag, NOTICE_ID)
  }

  fun tray(context: Context): Tray =
    object : Tray {
      override fun shown() =
        context
          .getSystemService(NotificationManager::class.java)
          .activeNotifications
          .filter { it.id == NOTICE_ID }
          .mapNotNull { posted -> posted.tag?.let { it to posted.postTime } }
          .toMap()

      override fun remove(tag: String) = cancel(context, tag)
    }

  private fun notification(context: Context, spec: NoticeSpec): Notification {
    val hidden =
      NotificationCompat.Builder(context, spec.channel)
        .setSmallIcon(R.drawable.ic_stat)
        .setContentTitle("Hand: alert")
        .build()
    return NotificationCompat.Builder(context, spec.channel)
      .setSmallIcon(R.drawable.ic_stat)
      .setContentTitle(spec.title)
      .setContentText(spec.text)
      .setSubText(spec.subText)
      .setStyle(NotificationCompat.BigTextStyle().bigText(spec.text))
      .setVisibility(spec.visibility)
      .setPublicVersion(hidden)
      .setAutoCancel(true)
      .setContentIntent(open(context, spec))
      .build()
  }

  private fun open(context: Context, spec: NoticeSpec?): PendingIntent {
    val tap = tapOf(spec)
    val intent =
      if (tap.uri != null) {
        Intent(tap.action, Uri.parse(tap.uri)).setPackage(context.packageName)
      } else {
        Intent(context, HandActivity::class.java).setAction(tap.action)
      }
    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    return PendingIntent.getActivity(
      context,
      spec?.tag.hashCode(),
      intent,
      PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
    )
  }
}
