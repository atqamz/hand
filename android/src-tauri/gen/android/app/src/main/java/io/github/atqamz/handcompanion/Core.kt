package io.github.atqamz.handcompanion

import android.content.Context

object Core {
  init {
    System.loadLibrary("hand_android_lib")
  }

  fun start(context: Context): String? {
    val app = context.applicationContext
    return nativeStart(app.dataDir.absolutePath, AppHost(app), app)
  }

  @JvmStatic private external fun nativeStart(dataDir: String, host: Any, context: Context): String?

  @JvmStatic external fun paired(): Boolean

  @JvmStatic external fun fleets(): String?

  @JvmStatic external fun unsaved(): Boolean

  @JvmStatic external fun phone(): String?

  @JvmStatic external fun offer(link: String): String?

  @JvmStatic external fun pair(name: String): String?

  @JvmStatic external fun cancel()

  @JvmStatic external fun open(link: String): String?

  @JvmStatic external fun forget(): Boolean

  @JvmStatic external fun forgetHost(host: String): Boolean

  @JvmStatic external fun signOutHost(host: String): String?

  @JvmStatic external fun checks(): String?

  @JvmStatic external fun watch()

  @JvmStatic external fun unwatch()

  @JvmStatic external fun sleep()

  @JvmStatic external fun wake(): Boolean

  @JvmStatic external fun poll(): Boolean

  @JvmStatic external fun live(fleet: String)

  @JvmStatic external fun unlive()

  @JvmStatic external fun resume()

  @JvmStatic external fun reconnect()

  @JvmStatic external fun networkChange()

  @JvmStatic
  external fun request(
    fleet: String,
    post: Boolean,
    path: String,
    csrf: String?,
    body: ByteArray?
  ): String?

  @JvmStatic external fun file(fleet: String, path: String): Any?

  @JvmStatic external fun range(fleet: String, route: String, from: Long, to: Long): Any?

  @JvmStatic
  external fun upload(fleet: String, csrf: String, name: String, bytes: ByteArray): String?
}
