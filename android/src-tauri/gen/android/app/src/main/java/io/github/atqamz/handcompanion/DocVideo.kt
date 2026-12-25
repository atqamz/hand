package io.github.atqamz.handcompanion

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaDataSource
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.media.MediaPlayer
import android.view.SurfaceHolder
import android.view.SurfaceView
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.viewinterop.AndroidView
import java.io.Closeable
import java.io.IOException
import java.util.concurrent.Callable
import java.util.concurrent.CancellationException
import java.util.concurrent.ExecutionException
import java.util.concurrent.Executors
import java.util.concurrent.FutureTask
import java.util.concurrent.RejectedExecutionException

const val STREAM_BLOCK = 256 * 1024
const val STREAM_AHEAD = 4

class Unplayable : IOException()

interface VideoPlayer : AudioPlayer {
  val width: Int
  val height: Int
  val loading: Boolean
    get() = false
  val broke: IOException?
    get() = null

  fun display(holder: SurfaceHolder?)

  fun setMuted(muted: Boolean) {}
}

internal fun audioFocusLoss(change: Int): Boolean =
  change == AudioManager.AUDIOFOCUS_LOSS ||
    change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT ||
    change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK

interface AudioFocus {
  fun hold(video: Boolean, onLost: () -> Unit): Boolean

  fun drop()
}

object NoAudioFocus : AudioFocus {
  override fun hold(video: Boolean, onLost: () -> Unit) = true

  override fun drop() {}
}

class PlatformAudioFocus(context: Context) : AudioFocus {
  private val manager = context.getSystemService(AudioManager::class.java)
  private val handler = Handler(Looper.getMainLooper())
  private var request: AudioFocusRequest? = null
  private var legacy: AudioManager.OnAudioFocusChangeListener? = null
  private var held = false

  override fun hold(video: Boolean, onLost: () -> Unit): Boolean {
    val audio = manager ?: return false
    if (held) return true
    val listener = AudioManager.OnAudioFocusChangeListener { change ->
      if (audioFocusLoss(change)) handler.post(onLost)
    }
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
      val built =
        AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
          .setAudioAttributes(
            AudioAttributes.Builder()
              .setUsage(AudioAttributes.USAGE_MEDIA)
              .setContentType(if (video) AudioAttributes.CONTENT_TYPE_MOVIE else AudioAttributes.CONTENT_TYPE_MUSIC)
              .build()
          )
          .setWillPauseWhenDucked(true)
          .setOnAudioFocusChangeListener(listener, handler)
          .build()
      request = built
      held = audio.requestAudioFocus(built) == AudioManager.AUDIOFOCUS_REQUEST_GRANTED
      if (!held) request = null
    } else {
      legacy = listener
      @Suppress("DEPRECATION")
      held = audio.requestAudioFocus(listener, AudioManager.STREAM_MUSIC, AudioManager.AUDIOFOCUS_GAIN) == AudioManager.AUDIOFOCUS_REQUEST_GRANTED
      if (!held) legacy = null
    }
    return held
  }

  override fun drop() {
    val audio = manager ?: return
    if (!held) return
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
      request?.let(audio::abandonAudioFocusRequest)
    } else {
      @Suppress("DEPRECATION")
      audio.abandonAudioFocus(legacy)
    }
    held = false
    request = null
    legacy = null
  }
}

fun interface VideoOpener {
  @Throws(IOException::class)
  fun open(fleet: String, route: String, size: Long, events: AudioEvents): VideoPlayer
}

class RangedReader(
  val size: Long,
  private val ahead: Int = STREAM_AHEAD,
  private val fetch: (Long, Long) -> ByteArray?
) : Closeable {
  private val threads =
    Executors.newFixedThreadPool(ahead + 1) { runnable ->
      Thread(runnable, "hand-video-block").apply { isDaemon = true }
    }

  private val blocks = LinkedHashMap<Long, FutureTask<ByteArray>>(16, 0.75f, true)

  @Volatile private var closed = false

  @Volatile
  var waiting = false
    private set

  @Volatile
  var broke: IOException? = null
    private set

  @Synchronized
  fun read(position: Long, buffer: ByteArray, offset: Int, count: Int): Int {
    if (position < 0 || position >= size) return -1
    try {
      val index = position / STREAM_BLOCK
      val early = want(index)
      val task =
        if (early.isDone && runCatching { early.get() }.isFailure) {
          drop(index)
          want(index)
        } else {
          early
        }
      val held = await(index, task)
      if (closed) throw closedError()
      broke = null
      return readSlice(held, position - index * STREAM_BLOCK, buffer, offset, count)
    } catch (error: IOException) {
      broke = error
      throw error
    }
  }

  private fun closedError(cause: Throwable? = null) = IOException("The video was closed.", cause)

  private fun want(index: Long): FutureTask<ByteArray> =
    synchronized(blocks) {
      if (closed) throw closedError()
      val window = index..minOf(index + ahead, (size - 1) / STREAM_BLOCK)
      if (index !in blocks) {
        blocks.entries.removeAll { (at, task) -> (at !in window && !task.isDone).also { if (it) task.cancel(true) } }
      }
      for (at in window) {
        if (at !in blocks) blocks[at] = started(at)
      }
      window.reversed().forEach { blocks[it] }
      val eldest = blocks.values.iterator()
      while (blocks.size > 2 * (ahead + 1)) {
        eldest.next().cancel(true)
        eldest.remove()
      }
      blocks.getValue(index)
    }

  private fun started(index: Long): FutureTask<ByteArray> {
    val start = index * STREAM_BLOCK
    val end = minOf(start + STREAM_BLOCK, size) - 1
    val task =
      FutureTask(
        Callable {
          val fetched = fetch(start, end)
          if (fetched == null || fetched.size.toLong() != end - start + 1) {
            throw IOException("The Board did not answer the range.")
          }
          fetched
        }
      )
    try {
      threads.execute(task)
    } catch (rejected: RejectedExecutionException) {
      throw closedError(rejected)
    }
    return task
  }

  private fun drop(index: Long) {
    synchronized(blocks) { blocks.remove(index) }
  }

  private fun await(index: Long, task: FutureTask<ByteArray>): ByteArray {
    waiting = !task.isDone
    try {
      return task.get()
    } catch (stopped: CancellationException) {
      throw closedError(stopped)
    } catch (failed: ExecutionException) {
      drop(index)
      throw failed.cause as? IOException ?: IOException("The video could not be read.", failed.cause)
    } catch (interrupted: InterruptedException) {
      Thread.currentThread().interrupt()
      throw closedError(interrupted)
    } finally {
      waiting = false
    }
  }

  override fun close() {
    closed = true
    synchronized(blocks) {
      blocks.values.forEach { it.cancel(true) }
      blocks.clear()
    }
    threads.shutdownNow()
  }
}

private class StreamSource(private val reader: RangedReader) : MediaDataSource() {
  override fun readAt(position: Long, buffer: ByteArray, offset: Int, size: Int) =
    reader.read(position, buffer, offset, size)

  override fun getSize() = reader.size

  override fun close() = reader.close()
}

internal fun releaseStream(reader: Closeable, release: () -> Unit) {
  try {
    reader.close()
  } finally {
    release()
  }
}

object PlatformVideo : VideoOpener {
  override fun open(fleet: String, route: String, size: Long, events: AudioEvents): VideoPlayer {
    val reader = RangedReader(size) { from, to -> fileBytes(Core.range(fleet, route, from, to)) }
    val player = MediaPlayer()
    try {
      player.setAudioAttributes(
        AudioAttributes.Builder()
          .setUsage(AudioAttributes.USAGE_MEDIA)
          .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE)
          .build()
      )
      player.setDataSource(StreamSource(reader))
      player.setOnCompletionListener { events.ended() }
      player.setOnErrorListener { _, _, _ ->
        events.failed()
        true
      }
      player.prepare()
    } catch (error: Exception) {
      releaseStream(reader, player::release)
      throw reader.broke ?: Unplayable()
    }
    return object : VideoPlayer {
      override val duration = player.duration.coerceAtLeast(0)
      override val width = player.videoWidth
      override val height = player.videoHeight
      override val position
        get() = player.currentPosition

      override val loading
        get() = reader.waiting

      override val broke
        get() = reader.broke

      override fun start() = player.start()

      override fun pause() = player.pause()

      override fun seekTo(millis: Int) = player.seekTo(millis)

      override fun display(holder: SurfaceHolder?) =
        try {
          player.setDisplay(holder)
        } catch (_: IllegalStateException) {}

      override fun setMuted(muted: Boolean) =
        try {
          player.setVolume(if (muted) 0f else 1f, if (muted) 0f else 1f)
        } catch (_: IllegalStateException) {}

      override fun release() = releaseStream(reader, player::release)
    }
  }
}

@Composable
fun VideoSurface(playing: Boolean, onSurface: (SurfaceHolder?) -> Unit, modifier: Modifier) {
  AndroidView(
    {
      SurfaceView(it).apply {
        holder.addCallback(
          object : SurfaceHolder.Callback {
            override fun surfaceCreated(holder: SurfaceHolder) = onSurface(holder)

            override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {}

            override fun surfaceDestroyed(holder: SurfaceHolder) = onSurface(null)
          }
        )
      }
    },
    modifier,
    update = { it.keepScreenOn = playing }
  )
}
