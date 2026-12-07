package io.github.atqamz.handcompanion

import android.content.Context

class AppHost(private val context: Context) {
  fun keystore(operation: Int, data: ByteArray): ByteArray =
    try {
      val output =
        when (operation) {
          PROBE -> ByteArray(0).also { KeystoreSealer.probe() }
          SEAL -> KeystoreSealer.seal(data)
          else -> KeystoreSealer.open(data)
        }
      byteArrayOf(0) + output
    } catch (error: SealError) {
      byteArrayOf(1) + "${error.code}\n${error.message}".toByteArray()
    }

  fun alert(
    fleetId: String,
    fleetName: String,
    kind: String,
    reference: String,
    text: String,
    link: String?
  ): Boolean =
    Notifier.post(
      context,
      alertSpec(fleetId, fleetName, kind, reference, text, link, noticeHost(phoneInfo(Core.phone()), fleetId))
    )

  fun live(fleet: String, topic: String, json: String) {
    LiveBus.shared.publish(fleet, topic, json)
  }

  fun link(fleet: String, state: String, since: Long) {
    LiveBus.shared.link(fleet, state, since)
  }

  fun stopService() {
    AlertService.stop(context)
  }

  fun unreadable() {
    Notifier.post(context, unreadableSpec())
  }

  fun unpaired(fleetId: String, fleetName: String?) {
    Notifier.post(context, unpairedSpec(fleetId, fleetName, noticeHost(phoneInfo(Core.phone()), fleetId)))
  }

  private companion object {
    const val PROBE = 0
    const val SEAL = 1
  }
}
