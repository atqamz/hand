package io.github.atqamz.handcompanion

import android.app.AlarmManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.os.BatteryManager
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import java.util.concurrent.Executors
import java.util.concurrent.RejectedExecutionException
import java.util.concurrent.atomic.AtomicBoolean

class AlertService : Service(), IdleEffects, WatchdogEffects {
  private var watching = false
  private var started = false
  private var listening = false
  private val handler = Handler(Looper.getMainLooper())
  private val pending = AtomicBoolean(false)
  private val worker = AlertWorker()
  private val reader = Executors.newSingleThreadExecutor()
  private val idle = IdleCycle(this)
  private val watchdog = Watchdog(this)
  @Volatile private var shown: String? = null
  private val tell = Runnable {
    pending.set(false)
    if (!idle.asleep) Core.networkChange()
  }
  private val workLock by lazy {
    getSystemService(PowerManager::class.java)
      .newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "$TAG:work")
      .apply { setReferenceCounted(false) }
  }
  private val alarmIntent by lazy {
    PendingIntent.getBroadcast(
      this,
      0,
      Intent(this, PollReceiver::class.java),
      PendingIntent.FLAG_IMMUTABLE
    )
  }
  private val watchdogIntent by lazy {
    PendingIntent.getBroadcast(
      this,
      2,
      Intent(this, PollReceiver::class.java).setAction(ACTION_WATCHDOG),
      PendingIntent.FLAG_IMMUTABLE
    )
  }
  private val ticker =
    object : Runnable {
      override fun run() {
        refreshNotice()
        handler.postDelayed(this, TICK_MS)
      }
    }
  private val graceIntent by lazy {
    PendingIntent.getBroadcast(
      this,
      1,
      Intent(this, PollReceiver::class.java).setAction(ACTION_GRACE),
      PendingIntent.FLAG_IMMUTABLE
    )
  }

  private val inputs =
    object : BroadcastReceiver() {
      override fun onReceive(context: Context, intent: Intent) {
        when (intent.action) {
          Intent.ACTION_SCREEN_ON -> idle.onScreen(true)
          Intent.ACTION_SCREEN_OFF -> idle.onScreen(false)
          Intent.ACTION_USER_PRESENT -> idle.onUnlocked()
          Intent.ACTION_POWER_CONNECTED -> idle.onCharging(true)
          Intent.ACTION_POWER_DISCONNECTED -> idle.onCharging(false)
        }
      }
    }

  private fun changed() {
    if (pending.compareAndSet(false, true)) handler.postDelayed(tell, COALESCE_MS)
  }

  private val networkChanged =
    object : ConnectivityManager.NetworkCallback() {
      override fun onAvailable(network: Network) = changed()

      override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) =
        changed()
    }

  override fun onBind(intent: Intent?): IBinder? = null

  override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
    if (!begin()) return START_NOT_STICKY
    Log.i(TAG, "service start id=$startId restart=${intent == null}")
    return START_STICKY
  }

  override fun onTaskRemoved(rootIntent: Intent?) {
    if (!running && begin()) Log.i(TAG, "service start after task removal")
  }

  private fun begin(): Boolean {
    Notifier.ensureChannels(this)
    try {
      ServiceCompat.startForeground(
        this,
        Notifier.SERVICE_ID,
        Notifier.permanent(this),
        ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
      )
    } catch (error: Exception) {
      Log.w(TAG, "foreground start refused: ${error.javaClass.simpleName}")
      stopSelf()
      return false
    }
    if (Core.start(this) != null) {
      Log.w(TAG, "core did not start")
      stopSelf()
      return false
    }
    running = true
    current = this
    Notifier.cancel(this, stoppedSpec().tag)
    if (!started) {
      started = true
      since = System.currentTimeMillis()
      awaken()
      watchNetwork()
      watchInputs()
      watchdog.start(since ?: 0L, idle.asleep)
      handler.postDelayed(ticker, TICK_MS)
    }
    return true
  }

  private fun lastCheck(): Long? = parseChecks(Core.checks()).values.maxOrNull()

  fun watchdogDue() {
    if (worker.replaceIfStuck()) Log.w(TAG, "a core call is stuck, new worker")
    if (idle.asleep) worker.execute { if (idle.asleep) Core.sleep() }
    watchdog.onAlarm(System.currentTimeMillis(), lastCheck(), idle.asleep)
    refreshNotice()
  }

  override fun elapsedMs() = SystemClock.elapsedRealtime()

  override fun armWatchdog(delayMs: Long) = arm(watchdogIntent, delayMs)

  override fun restart(reason: String) {
    Log.w(TAG, "feed restart: $reason")
    if (idle.asleep) {
      idle.onAlarm()
    } else {
      worker.execute { replaced ->
        Core.unwatch()
        if (replaced() || !Core.wake() || replaced()) return@execute
        Core.watch()
        if (!replaced()) Core.reconnect()
      }
    }
  }

  private fun refreshNotice() {
    try {
      reader.execute {
        val checks = AlertChecks(parseChecks(Core.checks()), since, System.currentTimeMillis())
        val line = noticeLine(hostChecks(phoneInfo(Core.phone()), checks))
        if (line != shown) {
          shown = line
          Notifier.refreshPermanent(this, line)
        }
      }
    } catch (error: RejectedExecutionException) {
      Log.w(TAG, "notice refresh after stop")
    }
  }

  private fun watchInputs() {
    val filter =
      IntentFilter().apply {
        addAction(Intent.ACTION_SCREEN_ON)
        addAction(Intent.ACTION_SCREEN_OFF)
        addAction(Intent.ACTION_USER_PRESENT)
        addAction(Intent.ACTION_POWER_CONNECTED)
        addAction(Intent.ACTION_POWER_DISCONNECTED)
      }
    ContextCompat.registerReceiver(this, inputs, filter, ContextCompat.RECEIVER_NOT_EXPORTED)
    listening = true
    val plugged =
      registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        ?.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) ?: 0
    idle.start(
      screenOn = getSystemService(PowerManager::class.java).isInteractive,
      charging = plugged != 0
    )
  }

  override fun armGrace(delayMs: Long) = arm(graceIntent, delayMs)

  override fun cancelGrace() = getSystemService(AlarmManager::class.java).cancel(graceIntent)

  override fun sleep() {
    Log.i(TAG, "idle sleep")
    watchdog.arm(true)
    held { if (idle.asleep) Core.sleep() }
  }

  override fun wake() {
    Log.i(TAG, "idle wake")
    watchdog.arm(false)
    awaken()
  }

  private fun awaken() {
    worker.execute { replaced ->
      val woke = Core.wake()
      if (replaced()) return@execute
      if (woke) {
        Core.watch()
      } else {
        onMain {
          if (!idle.onWakeFailed()) Log.w(TAG, "wake failed, giving up until the next idle cycle")
        }
      }
    }
  }

  override fun armAlarm(delayMs: Long) = arm(alarmIntent, delayMs)

  private fun arm(intent: PendingIntent, delayMs: Long) =
    getSystemService(AlarmManager::class.java)
      .setAndAllowWhileIdle(
        AlarmManager.ELAPSED_REALTIME_WAKEUP,
        SystemClock.elapsedRealtime() + delayMs,
        intent
      )

  override fun cancelAlarm() = getSystemService(AlarmManager::class.java).cancel(alarmIntent)

  override fun poll() {
    held { replaced ->
      val reached = Core.poll()
      if (replaced()) return@held
      onMain { idle.onPolled(reached) }
      refreshNotice()
    }
  }

  private fun onMain(task: () -> Unit) {
    handler.post { if (current === this) task() }
  }

  private fun held(task: (replaced: () -> Boolean) -> Unit) {
    workLock.acquire(WORK_LOCK_MS)
    try {
      worker.execute { replaced ->
        try {
          task(replaced)
        } finally {
          if (!replaced() && workLock.isHeld) workLock.release()
        }
      }
    } catch (error: RejectedExecutionException) {
      if (workLock.isHeld) workLock.release()
    }
  }

  private fun watchNetwork() {
    if (watching) return
    try {
      getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networkChanged)
      watching = true
    } catch (error: Exception) {
      Log.w(TAG, "network callback refused: ${error.javaClass.simpleName}")
    }
  }

  override fun onDestroy() {
    running = false
    since = null
    if (current === this) current = null
    if (listening) {
      unregisterReceiver(inputs)
      listening = false
    }
    if (started) {
      cancelAlarm()
      cancelGrace()
      getSystemService(AlarmManager::class.java).cancel(watchdogIntent)
      handler.removeCallbacks(ticker)
    }
    if (watching) {
      try {
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networkChanged)
      } catch (error: IllegalArgumentException) {
        Log.w(TAG, "network callback was not registered")
      }
      watching = false
    }
    handler.removeCallbacks(tell)
    worker.retire()
    if (workLock.isHeld) workLock.release()
    Core.unwatch()
    worker.execute { Core.wake() }
    worker.shutdown()
    reader.shutdown()
    Log.i(TAG, "service stop")
    super.onDestroy()
  }

  companion object {
    private const val TAG = "HandAlerts"
    private const val COALESCE_MS = 1000L
    private const val WORK_LOCK_MS = 60_000L
    private const val TICK_MS = 60_000L
    const val ACTION_GRACE = "io.github.atqamz.handcompanion.GRACE"
    const val ACTION_WATCHDOG = "io.github.atqamz.handcompanion.WATCHDOG"

    @Volatile var since: Long? = null
      private set

    @Volatile private var current: AlertService? = null

    @Volatile var running = false
      private set

    fun start(context: Context): Boolean {
      if (running) return true
      return try {
        ContextCompat.startForegroundService(context, Intent(context, AlertService::class.java))
        true
      } catch (error: Exception) {
        Log.w(TAG, "foreground start refused: ${error.javaClass.simpleName}")
        false
      }
    }

    private fun revive(context: Context) {
      if (!start(context)) Notifier.post(context, stoppedSpec())
    }

    fun alarm(context: Context) {
      val service = current
      if (service == null) revive(context) else service.idle.onAlarm()
    }

    fun watchdogAlarm(context: Context) {
      val service = current
      if (service == null) revive(context) else service.watchdogDue()
    }

    fun graceAlarm(context: Context) {
      val service = current
      if (service == null) revive(context) else service.idle.onGrace()
    }

    fun stop(context: Context) {
      running = false
      context.stopService(Intent(context, AlertService::class.java))
    }
  }
}
