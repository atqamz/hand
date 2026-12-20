package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import java.io.ByteArrayOutputStream

const val MAX_UPLOAD_PIXELS = 36_000_000L
const val MAX_IMAGE_SOURCE = 64L shl 20
private const val MAX_SAMPLE = 64

enum class Raster {
  Jpeg,
  Png,
  Gif,
  Other
}

class Scaled(val bytes: ByteArray, val width: Int, val height: Int)

interface ImageCodec {
  fun size(bytes: ByteArray): Pair<Int, Int>?

  fun encode(bytes: ByteArray, orientation: Int, sample: Int, png: Boolean, quality: Int): Scaled?
}

private val imageTypes = setOf("jpg", "jpeg", "png", "gif", "webp", "heic", "heif", "avif", "bmp")

fun isImageName(name: String, mime: String?) =
  mime?.startsWith("image/") == true || name.substringAfterLast('.', "").lowercase() in imageTypes

fun rasterOf(bytes: ByteArray): Raster =
  when {
    bytes.size > 3 && bytes[0] == 0xFF.toByte() && bytes[1] == 0xD8.toByte() -> Raster.Jpeg
    bytes.size > 8 && bytes[0] == 0x89.toByte() && bytes[1] == 'P'.code.toByte() -> Raster.Png
    bytes.size > 6 && bytes[0] == 'G'.code.toByte() && bytes[1] == 'I'.code.toByte() -> Raster.Gif
    else -> Raster.Other
  }

fun uploadName(name: String, mime: String?): String {
  if (!isImageName(name, mime)) return name
  val ext = name.substringAfterLast('.', "").lowercase()
  if (ext in setOf("jpg", "jpeg", "png", "gif")) return name
  val type = mime?.lowercase()
  if (type == "image/jpeg" || type == "image/png" || type == "image/gif") return name
  val stem = if ('.' in name) name.substringBeforeLast('.') else name
  return "${stem.ifEmpty { "image" }}.jpg"
}

fun scaleFor(width: Int, height: Int, limit: Long = MAX_UPLOAD_PIXELS): Int {
  var sample = 1
  while ((width.toLong() / sample) * (height.toLong() / sample) > limit) sample *= 2
  return sample
}

private const val SOS = 0xDA
private const val EOI = 0xD9
private const val APP1 = 0xE1
private const val APP2 = 0xE2
private const val APP13 = 0xED
private const val COM = 0xFE
private val MPF_HEAD = byteArrayOf('M'.code.toByte(), 'P'.code.toByte(), 'F'.code.toByte(), 0)
private val EXIF_HEAD = byteArrayOf('E'.code.toByte(), 'x'.code.toByte(), 'i'.code.toByte(), 'f'.code.toByte(), 0, 0)

private fun u16(b: ByteArray, at: Int) = ((b[at].toInt() and 0xFF) shl 8) or (b[at + 1].toInt() and 0xFF)

private fun exifOrientation(b: ByteArray, from: Int, to: Int): Int {
  val start = from + 6
  if (to - start < 12) return 1
  val little = b[start] == 'I'.code.toByte()
  if (!little && b[start] != 'M'.code.toByte()) return 1
  fun s(at: Int) = if (little) (b[at].toInt() and 0xFF) or ((b[at + 1].toInt() and 0xFF) shl 8) else u16(b, at)
  fun l(at: Int) =
    if (little) s(at).toLong() or (s(at + 2).toLong() shl 16) else (s(at).toLong() shl 16) or s(at + 2).toLong()
  val ifd = start + l(start + 4).toInt()
  if (ifd < start || ifd + 2 > to) return 1
  val count = s(ifd)
  for (i in 0 until count) {
    val entry = ifd + 2 + i * 12
    if (entry + 12 > to) return 1
    if (s(entry) == 0x0112) return s(entry + 8).takeIf { it in 1..8 } ?: 1
  }
  return 1
}

fun jpegOrientation(bytes: ByteArray): Int {
  var at = 2
  while (at + 4 <= bytes.size && bytes[at] == 0xFF.toByte()) {
    val marker = bytes[at + 1].toInt() and 0xFF
    if (marker == SOS) return 1
    val length = u16(bytes, at + 2)
    val end = at + 2 + length
    if (end > bytes.size) return 1
    if (marker == APP1 && length >= 8 && bytes.copyOfRange(at + 4, at + 10).contentEquals(EXIF_HEAD)) {
      return exifOrientation(bytes, at + 4, end)
    }
    at = end
  }
  return 1
}

private fun orientationSegment(orientation: Int): ByteArray {
  val tiff =
    byteArrayOf(
      'M'.code.toByte(), 'M'.code.toByte(), 0, 0x2A, 0, 0, 0, 8,
      0, 1,
      0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, orientation.toByte(), 0, 0,
      0, 0, 0, 0
    )
  val length = 2 + EXIF_HEAD.size + tiff.size
  return byteArrayOf(0xFF.toByte(), APP1.toByte(), (length shr 8).toByte(), length.toByte()) + EXIF_HEAD + tiff
}

fun stripJpeg(bytes: ByteArray): ByteArray? {
  if (rasterOf(bytes) != Raster.Jpeg) return bytes
  val orientation = jpegOrientation(bytes)
  val out = ByteArrayOutputStream(bytes.size)
  out.write(bytes, 0, 2)
  if (orientation != 1) out.write(orientationSegment(orientation))
  var at = 2
  while (true) {
    if (at + 4 > bytes.size || bytes[at] != 0xFF.toByte()) return null
    val marker = bytes[at + 1].toInt() and 0xFF
    if (marker == EOI) return null
    val length = u16(bytes, at + 2)
    val end = at + 2 + length
    if (length < 2 || end > bytes.size) return null
    val mpf = marker == APP2 && length >= 8 && bytes.copyOfRange(at + 4, at + 8).contentEquals(MPF_HEAD)
    val kept = marker != APP1 && marker != APP13 && marker != COM && !mpf
    if (kept) out.write(bytes, at, end - at)
    at = end
    if (marker != SOS) continue
    var i = at
    while (true) {
      if (i + 1 >= bytes.size) return null
      if (bytes[i] != 0xFF.toByte()) {
        i++
        continue
      }
      val next = bytes[i + 1].toInt() and 0xFF
      if (next == 0xFF) {
        i++
      } else if (next == 0 || next in 0xD0..0xD7) {
        i += 2
      } else {
        break
      }
    }
    out.write(bytes, at, i - at)
    at = i
    if ((bytes[i + 1].toInt() and 0xFF) == EOI) {
      out.write(bytes, i, 2)
      return out.toByteArray()
    }
  }
}

private val pngDropped = setOf("eXIf", "iTXt", "tEXt", "zTXt")

fun stripPng(bytes: ByteArray): ByteArray? {
  if (rasterOf(bytes) != Raster.Png) return bytes
  val out = ByteArrayOutputStream(bytes.size)
  out.write(bytes, 0, 8)
  var at = 8
  while (at + 12 <= bytes.size) {
    val length = (u16(bytes, at).toLong() shl 16) or u16(bytes, at + 2).toLong()
    val end = at + 12L + length
    if (end > bytes.size) return null
    val type = String(bytes, at + 4, 4, Charsets.ISO_8859_1)
    if (type !in pngDropped) out.write(bytes, at, (end - at).toInt())
    at = end.toInt()
    if (type == "IEND") return out.toByteArray()
  }
  return null
}

fun prepareImage(bytes: ByteArray, codec: ImageCodec, limit: Long = MAX_UPLOAD_BYTES): ByteArray {
  val raster = rasterOf(bytes)
  if (raster == Raster.Gif) {
    if (bytes.size > limit) return bytes
    val size = codec.size(bytes) ?: throw java.io.IOException("not an image")
    if (size.first.toLong() * size.second > MAX_UPLOAD_PIXELS) throw java.io.IOException("too many pixels")
    return bytes
  }
  val clean =
    when (raster) {
      Raster.Jpeg -> stripJpeg(bytes)
      Raster.Png -> stripPng(bytes)
      else -> null
    }
  val size = codec.size(bytes) ?: throw java.io.IOException("not an image")
  val orientation = if (raster == Raster.Jpeg) jpegOrientation(bytes) else 1
  if (clean != null && clean.size <= limit && size.first.toLong() * size.second <= MAX_UPLOAD_PIXELS) return clean
  val png = raster == Raster.Png
  var sample = scaleFor(size.first, size.second)
  var quality = 90
  while (true) {
    val done =
      try {
        codec.encode(bytes, orientation, sample, png, quality) ?: throw java.io.IOException("not an image")
      } catch (_: OutOfMemoryError) {
        if (sample >= MAX_SAMPLE) throw java.io.IOException("too big to decode")
        sample *= 2
        continue
      }
    if (done.bytes.size <= limit) return done.bytes
    if (!png && quality > 60) {
      quality -= 15
    } else {
      sample *= 2
      quality = 80
      if (done.width < 2 || done.height < 2) throw java.io.IOException("too small")
    }
  }
}

class AndroidImageCodec : ImageCodec {
  override fun size(bytes: ByteArray): Pair<Int, Int>? {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
    return if (options.outWidth > 0 && options.outHeight > 0) options.outWidth to options.outHeight else null
  }

  override fun encode(bytes: ByteArray, orientation: Int, sample: Int, png: Boolean, quality: Int): Scaled? {
    val options = BitmapFactory.Options().apply { inSampleSize = sample }
    var bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options) ?: return null
    turn(orientation)?.let { matrix ->
      val turned = Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, matrix, true)
      if (turned !== bitmap) bitmap.recycle()
      bitmap = turned
    }
    val out = ByteArrayOutputStream()
    val format = if (png) Bitmap.CompressFormat.PNG else Bitmap.CompressFormat.JPEG
    bitmap.compress(format, quality, out)
    val done = Scaled(out.toByteArray(), bitmap.width, bitmap.height)
    bitmap.recycle()
    return done
  }

  private fun turn(orientation: Int): Matrix? {
    val matrix = Matrix()
    when (orientation) {
      2 -> matrix.preScale(-1f, 1f)
      3 -> matrix.postRotate(180f)
      4 -> matrix.preScale(1f, -1f)
      5 -> {
        matrix.postRotate(90f)
        matrix.preScale(-1f, 1f)
      }
      6 -> matrix.postRotate(90f)
      7 -> {
        matrix.postRotate(270f)
        matrix.preScale(-1f, 1f)
      }
      8 -> matrix.postRotate(270f)
      else -> return null
    }
    return matrix
  }
}
