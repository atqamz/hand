package io.github.atqamz.handcompanion

import android.media.AudioAttributes
import android.media.MediaDataSource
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

class Unplayable : IOException()

interface VideoPlayer : AudioPlayer {
  val width: Int
  val height: Int

  fun display(holder: SurfaceHolder?)
}

fun interface VideoOpener {
  @Throws(IOException::class)
  fun open(fleet: String, route: String, size: Long, events: AudioEvents): VideoPlayer
}

class ProxyLink(val base: String, val cookie: String)

fun proxyLink(answer: String?, fleet: String): ProxyLink? {
  val json = parse(answer)
  val port = json.field("port")?.toIntOrNull()?.takeIf { it in 1..65535 } ?: return null
  val cookie = json.field("cookie") ?: return null
  if (!Regex("hand_phone_${Regex.escape(fleet)}=[1-9][0-9]*\\.[0-9a-f]{64}").matches(cookie)) return null
  return ProxyLink("http://localhost:$port", cookie)
}

class RangedReader(
  val size: Long,
  private val fetch: (Long, Long) -> ByteArray?
) : Closeable {
  private val thread =
    Executors.newSingleThreadExecutor { runnable ->
      Thread(runnable, "hand-video-block").apply { isDaemon = true }
    }

  @Volatile private var from = -1L

  @Volatile private var block = ByteArray(0)

  @Volatile private var closed = false

  @Volatile private var waiting: FutureTask<ByteArray?>? = null

  @Volatile
  var broke: IOException? = null
    private set

  @Synchronized
  fun read(position: Long, buffer: ByteArray, offset: Int, count: Int): Int {
    if (position < 0 || position >= size) return -1
    try {
      if (closed) throw IOException("The video was closed.")
      if (position < from || position >= from + block.size) {
        val start = position / STREAM_BLOCK * STREAM_BLOCK
        val end = minOf(start + STREAM_BLOCK, size) - 1
        val task = FutureTask(Callable { fetch(start, end) })
        waiting = task
        val fetched =
          try {
            thread.execute(task)
            task.get()
          } catch (stopped: CancellationException) {
            throw IOException("The video was closed.", stopped)
          } catch (failed: ExecutionException) {
            throw failed.cause as? IOException ?: IOException("The video could not be read.", failed.cause)
          } catch (interrupted: InterruptedException) {
            Thread.currentThread().interrupt()
            throw IOException("The video was closed.", interrupted)
          } catch (rejected: RejectedExecutionException) {
            throw IOException("The video was closed.", rejected)
          } finally {
            waiting = null
          }
        if (closed) throw IOException("The video was closed.")
        if (fetched == null || fetched.size.toLong() != end - start + 1) {
          throw IOException("The Board did not answer the range.")
        }
        block = fetched
        from = start
        if (closed) block = ByteArray(0)
      }
    } catch (error: IOException) {
      broke = error
      throw error
    }
    val held = block
    val at = from
    if (closed) {
      val error = IOException("The video was closed.")
      broke = error
      throw error
    }
    return readSlice(held, position - at, buffer, offset, count)
  }

  override fun close() {
    closed = true
    waiting?.cancel(true)
    thread.shutdownNow()
    block = ByteArray(0)
    from = -1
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
    val reader = RangedReader(size) { from, to -> Core.range(fleet, route, from, to) }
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

      override fun start() = player.start()

      override fun pause() = player.pause()

      override fun seekTo(millis: Int) = player.seekTo(millis)

      override fun display(holder: SurfaceHolder?) =
        try {
          player.setDisplay(holder)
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
