package io.github.atqamz.handcompanion

import java.io.IOException
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

private fun bytesOf(vararg values: Int) = ByteArray(values.size) { values[it].toByte() }

private fun segment(marker: Int, payload: ByteArray): ByteArray {
  val length = payload.size + 2
  return bytesOf(0xFF, marker, length shr 8, length and 0xFF) + payload
}

private fun exif(orientation: Int): ByteArray {
  val tiff =
    "II".toByteArray() + bytesOf(0x2A, 0, 8, 0, 0, 0) +
      bytesOf(2, 0) +
      bytesOf(0x12, 0x01, 3, 0, 1, 0, 0, 0, orientation, 0, 0, 0) +
      bytesOf(0x25, 0x88, 4, 0, 1, 0, 0, 0, 40, 0, 0, 0) +
      bytesOf(0, 0, 0, 0) +
      "GPS-LAT-48.8584".toByteArray()
  return segment(0xE1, "Exif".toByteArray() + bytesOf(0, 0) + tiff)
}

private fun jpeg(orientation: Int = 1, trailer: String = "TRAILER-IMAGE", scan: Int = 0): ByteArray =
  bytesOf(0xFF, 0xD8) +
    segment(0xE0, "JFIF".toByteArray() + bytesOf(0, 1, 1)) +
    exif(orientation) +
    segment(0xFE, "secret comment".toByteArray()) +
    segment(0xE2, "MPF".toByteArray() + bytesOf(0, 1, 2)) +
    segment(0xE2, "ICC_PROFILE".toByteArray() + bytesOf(0, 1, 1)) +
    segment(0xDB, ByteArray(8) { 7 }) +
    segment(0xDA, bytesOf(1, 1, 0, 0, 63, 0)) +
    bytesOf(1, 2, 0xFF, 0, 3, 4) +
    ByteArray(scan) { 1 } +
    bytesOf(0xFF, 0xD9) +
    trailer.toByteArray()

private fun has(bytes: ByteArray, text: String) = String(bytes, Charsets.ISO_8859_1).contains(text)

private fun chunk(type: String, data: ByteArray) =
  bytesOf(data.size shr 24, data.size shr 16, data.size shr 8, data.size and 0xFF) +
    type.toByteArray() + data + bytesOf(0, 0, 0, 0)

private fun png(): ByteArray =
  bytesOf(0x89, 'P'.code, 'N'.code, 'G'.code, 13, 10, 26, 10) +
    chunk("IHDR", ByteArray(13)) +
    chunk("eXIf", "GPS-LAT-48.8584".toByteArray()) +
    chunk("tEXt", "Comment\u0000secret".toByteArray()) +
    chunk("IDAT", ByteArray(5) { 9 }) +
    chunk("IEND", ByteArray(0))

private class Codec(
  val width: Int,
  val height: Int,
  val produce: (sample: Int, png: Boolean, quality: Int) -> Int = { _, _, _ -> 1000 }
) : ImageCodec {
  val calls = mutableListOf<List<Any>>()

  override fun size(bytes: ByteArray) = if (bytes.isEmpty()) null else width to height

  override fun encode(bytes: ByteArray, orientation: Int, sample: Int, png: Boolean, quality: Int): Scaled {
    calls += listOf(orientation, sample, png, quality)
    return Scaled(ByteArray(produce(sample, png, quality)), width / sample, height / sample)
  }
}

class ImagePrepTest {
  @Test
  fun aStrippedJpegLosesItsLocationCommentAndTrailingImageButKeepsItsPixelsAndProfile() {
    val out = stripJpeg(jpeg(orientation = 1))
    assertFalse(has(out, "GPS-LAT"))
    assertFalse(has(out, "Exif"))
    assertFalse(has(out, "secret comment"))
    assertFalse(has(out, "MPF"))
    assertFalse(has(out, "TRAILER"))
    assertTrue(has(out, "JFIF"))
    assertTrue(has(out, "ICC_PROFILE"))
    assertEquals(0xD9.toByte(), out.last())
    assertEquals(1, jpegOrientation(out))
  }

  @Test
  fun aStrippedJpegKeepsOnlyItsOrientationSoItStillShowsUpright() {
    val out = stripJpeg(jpeg(orientation = 6))
    assertFalse(has(out, "GPS-LAT"))
    assertEquals(6, jpegOrientation(out))
    assertEquals(6, jpegOrientation(stripJpeg(out)))
  }

  @Test
  fun aStrippedPngLosesItsExifAndTextChunks() {
    val out = stripPng(png())
    assertFalse(has(out, "GPS-LAT"))
    assertFalse(has(out, "secret"))
    assertTrue(has(out, "IDAT"))
    assertTrue(has(out, "IEND"))
  }

  @Test
  fun anImageWithinTheLimitsIsOnlyStrippedNotRecompressed() {
    val codec = Codec(4000, 3000)
    val out = prepareImage(jpeg(orientation = 6), codec)
    assertTrue(codec.calls.isEmpty())
    assertArrayEquals(stripJpeg(jpeg(orientation = 6)), out)
  }

  @Test
  fun aFortyEightMegapixelPhotoIsScaledDownAndKeepsItsOrientation() {
    val codec = Codec(8000, 6000)
    val out = prepareImage(jpeg(orientation = 6), codec)
    assertEquals(listOf(listOf(6, 2, false, 90)), codec.calls)
    assertEquals(1000, out.size)
  }

  @Test
  fun aPhotoOverTenMebibytesIsRecompressedUntilItFits() {
    val codec =
      Codec(4000, 3000) { _, _, quality -> if (quality >= 80) 11 shl 20 else 9 shl 20 }
    val out = prepareImage(jpeg(scan = 11 shl 20), codec)
    assertEquals(9 shl 20, out.size)
    assertEquals(listOf(90, 75), codec.calls.map { it[3] })
  }

  @Test
  fun aPictureThatStaysTooBigIsHalvedAgain() {
    val codec = Codec(8000, 6000) { sample, _, _ -> if (sample < 4) 12 shl 20 else 3 shl 20 }
    val out = prepareImage(jpeg(), codec)
    assertEquals(3 shl 20, out.size)
    assertEquals(listOf(2, 2, 2, 4), codec.calls.map { it[1] })
  }

  @Test
  fun anOversizedPngStaysAPng() {
    val codec = Codec(8000, 6000) { sample, _, _ -> if (sample < 4) 14 shl 20 else 2 shl 20 }
    val out = prepareImage(png(), codec)
    assertEquals(2 shl 20, out.size)
    assertTrue(codec.calls.all { it[2] == true })
  }

  @Test
  fun aFormatThatCarriesMetadataIsReEncodedAsJpeg() {
    val codec = Codec(3000, 2000)
    val out = prepareImage("RIFFxxxxWEBPVP8 ".toByteArray(), codec)
    assertEquals(listOf(listOf(1, 1, false, 90)), codec.calls)
    assertEquals(1000, out.size)
  }

  @Test
  fun aGifIsLeftAlone() {
    val gif = "GIF89a....".toByteArray()
    assertArrayEquals(gif, prepareImage(gif, Codec(10, 10)))
  }

  @Test
  fun somethingThatIsNotAnImageIsRefused() {
    try {
      prepareImage(bytesOf(1, 2, 3, 4, 5, 6, 7, 8, 9), object : ImageCodec {
        override fun size(bytes: ByteArray): Pair<Int, Int>? = null

        override fun encode(bytes: ByteArray, orientation: Int, sample: Int, png: Boolean, quality: Int): Scaled? = null
      })
      fail("expected a refusal")
    } catch (_: IOException) {}
  }

  @Test
  fun theScaleHalvesUntilTheImageIsUnderThirtySixMegapixels() {
    assertEquals(1, scaleFor(6000, 6000))
    assertEquals(2, scaleFor(8000, 6000))
    assertEquals(4, scaleFor(16000, 12000))
    assertEquals(1, scaleFor(9000, 4000))
    assertEquals(2, scaleFor(9000, 4001))
  }

  @Test
  fun aNameKeepsItsExtensionUnlessTheBytesBecomeAJpeg() {
    val rows =
      listOf(
        Triple("IMG_1.jpg", "image/jpeg", "IMG_1.jpg"),
        Triple("shot.PNG", "image/png", "shot.PNG"),
        Triple("IMG_2.HEIC", "image/heic", "IMG_2.jpg"),
        Triple("pic.webp", null, "pic.jpg"),
        Triple("plain", "image/avif", "plain.jpg"),
        Triple("notes.txt", "text/plain", "notes.txt"),
        Triple("report.pdf", null, "report.pdf")
      )
    rows.forEach { (name, mime, want) -> assertEquals(name, want, uploadName(name, mime)) }
  }

  @Test
  fun onlyAnImageGoesThroughTheCodec() {
    val raw = "hello".toByteArray()
    assertArrayEquals(raw, uploadBytes(raw, false, Codec(10, 10)))
    val over = ByteArray((MAX_IMAGE_SOURCE + 1).toInt())
    assertEquals(over.size, uploadBytes(over, true, Codec(10, 10)).size)
  }
}
