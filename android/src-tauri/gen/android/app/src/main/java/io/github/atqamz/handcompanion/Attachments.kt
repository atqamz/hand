package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.LruCache
import java.net.URLEncoder
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable

@Serializable
data class Shot(
  val n: Int,
  val name: String,
  val label: String = "",
  val kind: String = "",
  val size: String = "",
  val image: Boolean = false,
  val missing: Boolean = false
)

sealed interface Part {
  data class Words(val text: String) : Part

  data class Piece(val shot: Shot) : Part
}

internal val attachmentToken = Regex("""\[attachment ([1-9][0-9]{0,3})]""")

fun inlineParts(text: String, shots: List<Shot>): List<Part> {
  val parts = mutableListOf<Part>()
  val placed = HashSet<Int>()
  var last = 0
  for (match in attachmentToken.findAll(text)) {
    val shot = shots.firstOrNull { it.n == match.groupValues[1].toInt() } ?: continue
    text.substring(last, match.range.first).trim().takeIf(String::isNotEmpty)?.let {
      parts += Part.Words(it)
    }
    parts += Part.Piece(shot)
    placed += shot.n
    last = match.range.last + 1
  }
  if (last == 0) {
    if (text.isNotEmpty()) parts += Part.Words(text)
  } else {
    text.substring(last).trim().takeIf(String::isNotEmpty)?.let { parts += Part.Words(it) }
  }
  shots.filter { it.n !in placed }.forEach { parts += Part.Piece(it) }
  return parts
}

const val MAX_PIXELS = 2_000_000
const val MAX_PAGE_PIXELS = 12_000_000
const val MAX_SOURCE_PIXELS = 100_000_000L
private const val CACHE_BYTES = 16 * 1024 * 1024
private const val CONCURRENT_FETCHES = 2

fun sampleSize(width: Int, height: Int, maxPixels: Int = MAX_PIXELS): Int {
  var size = 1
  while (((width + size - 1) / size).toLong() * ((height + size - 1) / size) > maxPixels) size *= 2
  return size
}

private fun bounds(bytes: ByteArray) =
  BitmapFactory.Options().apply {
    inJustDecodeBounds = true
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, this)
  }

fun tooManyPixels(bytes: ByteArray): Boolean =
  bounds(bytes).let { it.outWidth.toLong() * it.outHeight > MAX_SOURCE_PIXELS }

fun decodePage(bytes: ByteArray): Bitmap? = decodeBounded(bytes, MAX_PAGE_PIXELS)

fun decodeBounded(bytes: ByteArray, maxPixels: Int = MAX_PIXELS): Bitmap? {
  val bounds = bounds(bytes)
  val width = bounds.outWidth
  val height = bounds.outHeight
  if (width <= 0 || height <= 0 || width.toLong() * height > MAX_SOURCE_PIXELS) return null
  val options = BitmapFactory.Options().apply { inSampleSize = sampleSize(width, height, maxPixels) }
  return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
}

fun interface FileSource {
  fun file(fleet: String, path: String): ByteArray?
}

object CoreFiles : FileSource {
  override fun file(fleet: String, path: String): ByteArray = fileBytes(Core.file(fleet, path))
}

class AttachmentLoader(
  private val source: FileSource,
  private val io: CoroutineDispatcher = Dispatchers.IO,
  private val decode: (ByteArray) -> Bitmap? = ::decodeBounded
) {
  private val cache =
    object : LruCache<String, Bitmap>(CACHE_BYTES) {
      override fun sizeOf(key: String, value: Bitmap) = value.byteCount
    }
  private val gate = Semaphore(CONCURRENT_FETCHES)

  fun cached(fleet: String, name: String): Bitmap? = cache.get("$fleet/$name")

  suspend fun image(fleet: String, name: String): Bitmap? =
    load(fleet, "$fleet/$name") {
      "/api/v1/inbox/" + URLEncoder.encode(name, "UTF-8").replace("+", "%20")
    }

  fun cachedPicture(fleet: String, path: String): Bitmap? = cache.get("$fleet/doc/$path")

  suspend fun picture(fleet: String, path: String): Bitmap? =
    load(fleet, "$fleet/doc/$path") { "/api/v1/doc/${docRoute(path)}?raw" }

  suspend fun firstPicture(fleet: String, paths: List<String>): Pair<String, Bitmap?> {
    for (path in paths) {
      try {
        return path to fetch(fleet, "$fleet/doc/$path") { "/api/v1/doc/${docRoute(path)}?raw" }
      } catch (failed: FileFailed) {
        if (failed.error !is BoardError.NotFound) return path to null
      }
    }
    return paths.first() to null
  }

  suspend fun firstFile(fleet: String, paths: List<String>): String =
    withContext(io) {
      paths.firstOrNull {
        try {
          source.file(fleet, "/api/v1/doc/${docRoute(it)}")
          true
        } catch (failed: FileFailed) {
          failed.error !is BoardError.NotFound
        }
      } ?: paths.first()
    }

  private suspend fun load(fleet: String, key: String, route: () -> String): Bitmap? =
    try {
      fetch(fleet, key, route)
    } catch (_: FileFailed) {
      null
    }

  private suspend fun fetch(fleet: String, key: String, route: () -> String): Bitmap? {
    cache.get(key)?.let { return it }
    return gate.withPermit {
      cache.get(key)
        ?: withContext(io) {
          source.file(fleet, route())?.takeIf { it.size <= IMAGE_LIMIT }?.let(decode)
        }?.also { cache.put(key, it) }
    }
  }
}

internal val appAttachments by lazy { AttachmentLoader(CoreFiles) }
