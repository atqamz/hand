package io.github.atqamz.handcompanion

import android.media.AudioManager
import java.io.Closeable
import java.io.File
import java.io.IOException
import java.util.concurrent.CountDownLatch
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.FutureTask
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.DelicateCoroutinesApi
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.GlobalScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f000000000007"

private fun clip(kind: String, size: Long, name: String) =
  Raw(
    200,
    """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},"data":{"path":"reports/$name","name":"$name","kind":"$kind","text":false,"size":$size}}"""
  )

private class ClipBoard(var answer: () -> Raw) : Transport {
  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?) = answer()
}

private class FakeClip(
  override val duration: Int = 90_000,
  override val width: Int = 1280,
  override val height: Int = 720
) : VideoPlayer {
  override var position = 0
  override var loading = false
  override var broke: IOException? = null
  var released = false
  var running = false
  var silent = false
  val shown = mutableListOf<Boolean>()
  val seeks = mutableListOf<Int>()
  val mutes = mutableListOf<Boolean>()

  override fun start() {
    running = true
  }

  override fun pause() {
    running = false
  }

  override fun seekTo(millis: Int) {
    seeks += millis
    position = millis
  }

  override fun display(holder: android.view.SurfaceHolder?) {
    shown += holder != null
  }

  override fun setMuted(muted: Boolean) {
    silent = muted
    mutes += muted
  }

  override fun release() {
    released = true
  }
}

private class RecordingFocus : AudioFocus {
  var holds = 0
  var drops = 0
  var video = false
  var allow = true
  var onLost: (() -> Unit)? = null

  override fun hold(video: Boolean, onLost: () -> Unit): Boolean {
    holds++
    this.video = video
    this.onLost = if (allow) onLost else null
    return allow
  }

  override fun drop() {
    drops++
    onLost = null
  }
}

private class FakeVideos : VideoOpener {
  val clips = CopyOnWriteArrayList<FakeClip>()
  val asked = CopyOnWriteArrayList<String>()
  var failure: IOException? = null
  var events: AudioEvents? = null
  var entered: CountDownLatch? = null
  var gate: CountDownLatch? = null

  override fun open(fleet: String, route: String, size: Long, events: AudioEvents): VideoPlayer {
    asked += "$fleet $route $size"
    val held = gate
    entered?.countDown()
    held?.await(5, TimeUnit.SECONDS)
    failure?.let { throw it }
    this.events = events
    return FakeClip().also { clips += it }
  }
}

@OptIn(ExperimentalCoroutinesApi::class, DelicateCoroutinesApi::class)
class DocVideoTest {
  @get:Rule val main = MainRule()

  private val videos = FakeVideos()
  private val unused = FileSource { _, _ -> throw AssertionError("a video is never fetched whole") }

  private fun model(size: Long = 40_000_000, path: String = "reports/clip one.mp4") =
    DocModel(FLEET, path, ClipBoard { clip("video", size, "clip one.mp4") }, files = unused, videoOpener = videos)

  @Test
  fun aVideoIsOpenedByFleetRouteAndSizeWithoutAWholeFetch() = runBlocking {
    val model = model()
    model.load()
    assertEquals(listOf("$FLEET reports/clip%20one.mp4 40000000"), videos.asked.toList())
    assertEquals(Playback(duration = 90_000, width = 1280, height = 720), model.state.value.audio)
    assertEquals(DocBody.Video, docBody(model.state.value))
  }

  @Test
  fun aVideoIsNeverStartedByLoading() = runBlocking {
    val model = model()
    model.load()
    assertFalse(videos.clips[0].running)
    assertFalse(model.state.value.audio!!.playing)
  }

  @Test
  fun aVideoAboveTheAudioLimitStillOpens() = runBlocking {
    val model = model(MEDIA_LIMIT * 20)
    model.load()
    assertEquals(1, videos.clips.size)
  }

  @Test
  fun aCodecTheDeviceLacksIsANoticeNotAProblem() = runBlocking {
    videos.failure = Unplayable()
    val model = model()
    model.load()
    assertEquals("This video can't be played here.", model.state.value.notice?.title)
    assertNull(model.state.value.audio)
    assertNull(model.state.value.problem)
    assertEquals(DocBody.MediaNotice, docBody(model.state.value))
  }

  @Test
  fun anUnreachableStreamIsAProblemWithRetry() = runBlocking {
    videos.failure = IOException("down")
    val model = model()
    model.load()
    assertEquals("The video could not be loaded.", model.state.value.problem)
    assertEquals(DocBody.Failed, docBody(model.state.value))
    videos.failure = null
    model.load()
    assertNull(model.state.value.problem)
    assertEquals(DocBody.Video, docBody(model.state.value))
  }

  @Test
  fun aVideoThatCannotBeFetchedNamesItsCauseOnTheFirstAndALaterOpen() = runBlocking {
    videos.failure = FileFailed(BoardError.Unreachable)
    val model = model()
    model.load()
    assertEquals("The Board could not be reached. Check the host, then Retry.", model.state.value.problem)
    videos.failure = null
    model.load()
    model.release()
    videos.failure = FileFailed(BoardError.NotFound(null))
    model.start()
    assertEquals(
      "The video could not be played. There is no file at this path now. Go back, or press Retry later.",
      model.state.value.audio!!.error
    )
  }

  @Test
  fun leavingTheScreenReleasesThePlayerAndPlayingAgainReopensAtThePosition() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.clips[0].position = 12_000
    model.release()
    assertTrue(videos.clips[0].released)
    assertEquals(Playback(false, 12_000, 90_000, null, 1280, 720), model.state.value.audio)
    model.start()
    assertEquals(2, videos.clips.size)
    assertEquals(listOf(12_000), videos.clips[1].seeks)
    assertTrue(videos.clips[1].running)
  }

  @Test
  fun clearingTheModelReleasesThePlayerAndNothingReopens() = runBlocking {
    val model = model()
    model.load()
    model.start()
    model.onCleared()
    assertTrue(videos.clips[0].released)
    model.start()
    assertEquals(1, videos.clips.size)
  }

  @Test
  fun loadingAgainReleasesTheEarlierPlayer() = runBlocking {
    val model = model()
    model.load()
    model.load()
    assertTrue(videos.clips[0].released)
    assertFalse(videos.clips[1].released)
  }

  @Test
  fun aPlaybackErrorReleasesThePlayerAndALaterSuccessClearsIt() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.events!!.failed()
    assertTrue(videos.clips[0].released)
    assertEquals("The video stopped with an error.", model.state.value.audio!!.error)
    assertFalse(model.state.value.audio!!.playing)
    model.start()
    assertNull(model.state.value.audio!!.error)
    assertTrue(model.state.value.audio!!.playing)
  }

  @Test
  fun aFailedReopenSaysVideoAndALaterReopenClearsIt() = runBlocking {
    val model = model()
    model.load()
    model.release()
    videos.failure = IOException("down")
    model.start()
    assertEquals("The video could not be played.", model.state.value.audio!!.error)
    videos.failure = null
    model.start()
    assertNull(model.state.value.audio!!.error)
    assertTrue(model.state.value.audio!!.playing)
  }

  @Test
  fun theReaderFetchesAheadOfThePlayerAndNoFurther() {
    val asked = CopyOnWriteArrayList<Long>()
    val first = CountDownLatch(5)
    val next = CountDownLatch(6)
    val reader =
      RangedReader(STREAM_BLOCK * 40L) { from, to ->
        asked += from / STREAM_BLOCK
        first.countDown()
        next.countDown()
        ByteArray((to - from + 1).toInt())
      }
    reader.read(0, ByteArray(10), 0, 10)
    assertTrue("only $asked was asked", first.await(5, TimeUnit.SECONDS))
    assertEquals(listOf(0L, 1L, 2L, 3L, 4L), asked.sorted())
    reader.read(STREAM_BLOCK.toLong(), ByteArray(10), 0, 10)
    assertTrue("only $asked was asked", next.await(5, TimeUnit.SECONDS))
    assertEquals(listOf(0L, 1L, 2L, 3L, 4L, 5L), asked.sorted())
    for (block in 2L until 40L) reader.read(block * STREAM_BLOCK, ByteArray(10), 0, 10)
    assertTrue("the reader holds more than it needs", (field(reader, "blocks") as Map<*, *>).size <= 10)
    reader.close()
    assertBlockDropped(reader)
  }

  @Test
  fun aSlowStretchAndAReopenShowAsLoadingAndASecondPressOpensNothing() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.clips[0].loading = true
    model.tick()
    assertTrue(model.state.value.audio!!.loading)
    videos.clips[0].loading = false
    model.tick()
    assertFalse(model.state.value.audio!!.loading)
    model.release()
    videos.entered = CountDownLatch(1)
    videos.gate = CountDownLatch(1)
    val first = GlobalScope.launch(Dispatchers.IO) { model.start() }
    assertTrue(videos.entered!!.await(5, TimeUnit.SECONDS))
    assertTrue(model.state.value.audio!!.loading)
    val second = GlobalScope.launch(Dispatchers.IO) { model.start() }
    videos.gate!!.countDown()
    first.join()
    second.join()
    assertEquals(2, videos.clips.size)
    assertFalse(model.state.value.audio!!.loading)
    assertTrue(model.state.value.audio!!.playing)
  }

  @Test
  fun mutingChangesOnlyVolumeAndSurvivesReopenAndReload() = runBlocking {
    val model = model()
    model.load()
    model.start()
    model.toggleMute()
    assertTrue(model.state.value.audio!!.muted)
    assertTrue(videos.clips[0].silent)
    assertTrue(videos.clips[0].running)
    assertFalse(videos.clips[0].released)
    model.toggleMute()
    assertFalse(model.state.value.audio!!.muted)
    assertFalse(videos.clips[0].silent)
    model.toggleMute()
    model.release()
    assertTrue(model.state.value.audio!!.muted)
    model.start()
    assertEquals(2, videos.clips.size)
    assertTrue(videos.clips[1].silent)
    model.load()
    assertEquals(3, videos.clips.size)
    assertTrue(videos.clips[2].silent)
    assertTrue(model.state.value.audio!!.muted)
  }

  @Test
  fun fullScreenSurvivesReleaseAndReload() = runBlocking {
    val model = model()
    model.load()
    model.toggleFullscreen()
    assertTrue(model.state.value.audio!!.fullscreen)
    model.release()
    assertTrue(model.state.value.audio!!.fullscreen)
    model.start()
    assertTrue(model.state.value.audio!!.fullscreen)
    model.load()
    assertTrue(model.state.value.audio!!.fullscreen)
    model.toggleFullscreen()
    assertFalse(model.state.value.audio!!.fullscreen)
  }

  @Test
  fun playingHoldsAudioFocusAndPausingOrReleasingDropsIt() = runBlocking {
    val focus = RecordingFocus()
    val model =
      DocModel(
        FLEET,
        "reports/clip one.mp4",
        ClipBoard { clip("video", 40_000_000, "clip one.mp4") },
        files = unused,
        videoOpener = videos,
        focus = focus
      )
    model.load()
    assertEquals(0, focus.holds)
    model.start()
    assertEquals(1, focus.holds)
    assertTrue(focus.video)
    assertNotNull(focus.onLost)
    model.pause()
    assertEquals(1, focus.drops)
    model.start()
    assertEquals(2, focus.holds)
    model.release()
    assertEquals(2, focus.drops)
  }

  @Test
  fun deniedAudioFocusDoesNotStartPlayback() = runBlocking {
    val focus = RecordingFocus().apply { allow = false }
    val model =
      DocModel(
        FLEET,
        "reports/clip one.mp4",
        ClipBoard { clip("video", 40_000_000, "clip one.mp4") },
        files = unused,
        videoOpener = videos,
        focus = focus
      )
    model.load()
    model.start()
    assertEquals(1, focus.holds)
    assertFalse(model.state.value.audio!!.playing)
    assertFalse(model.state.value.audio!!.loading)
    assertFalse(videos.clips[0].running)
    assertEquals(0, focus.drops)
    focus.allow = true
    model.start()
    assertEquals(2, focus.holds)
    assertTrue(model.state.value.audio!!.playing)
    assertTrue(videos.clips[0].running)
  }

  @Test
  fun theFocusLossClassesThatPauseIncludeDuckableLoss() {
    assertTrue(audioFocusLoss(AudioManager.AUDIOFOCUS_LOSS))
    assertTrue(audioFocusLoss(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT))
    assertTrue(audioFocusLoss(AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK))
    assertFalse(audioFocusLoss(AudioManager.AUDIOFOCUS_GAIN))
  }

  @Test
  fun aFailedReloadKeepsMuteAndFullScreenForTheNextRetry() = runBlocking {
    val model = model()
    model.load()
    model.toggleMute()
    model.toggleFullscreen()
    assertTrue(model.state.value.audio!!.muted)
    assertTrue(model.state.value.audio!!.fullscreen)
    videos.failure = FileFailed(BoardError.Unreachable)
    model.load()
    assertNull(model.state.value.audio)
    videos.failure = null
    model.load()
    val restored = model.state.value.audio
    assertNotNull(restored)
    assertTrue(restored!!.muted)
    assertTrue(restored.fullscreen)
    assertEquals(2, videos.clips.size)
    assertTrue(videos.clips[1].silent)
  }

  @Test
  fun losingAudioFocusPausesPlayback() = runBlocking {
    val focus = RecordingFocus()
    val model =
      DocModel(
        FLEET,
        "reports/clip one.mp4",
        ClipBoard { clip("video", 40_000_000, "clip one.mp4") },
        files = unused,
        videoOpener = videos,
        focus = focus
      )
    model.load()
    model.start()
    focus.onLost!!.invoke()
    assertFalse(model.state.value.audio!!.playing)
    assertEquals(1, focus.drops)
    assertTrue(videos.clips[0].running.not())
  }

  @Test
  fun aLostConnectionSaysSoKeepsThePlaceAndOffersRetry() = runBlocking {
    val cause = "The Board could not be reached. Check the host, then press Retry."
    for (end in listOf<AudioEvents.() -> Unit>({ failed() }, { ended() })) {
      videos.clips.clear()
      videos.failure = null
      val model = model()
      model.load()
      model.start()
      videos.clips[0].position = 41_000
      model.tick()
      videos.clips[0].broke = FileFailed(BoardError.Unreachable)
      videos.events!!.end()
      var audio = model.state.value.audio!!
      assertEquals("The video stopped. $cause", audio.error)
      assertTrue(audio.retry)
      assertFalse(audio.playing)
      assertEquals(41_000, audio.position)
      videos.failure = FileFailed(BoardError.Unreachable)
      model.start()
      audio = model.state.value.audio!!
      assertEquals("The video could not be played. $cause", audio.error)
      assertTrue(audio.retry)
      videos.failure = null
      model.start()
      audio = model.state.value.audio!!
      assertNull(audio.error)
      assertFalse(audio.retry)
      assertEquals(listOf(41_000), videos.clips[1].seeks)
    }
  }

  @Test
  fun readingThePageAgainKeepsThePlaceAlsoAfterAReadThatFailed() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.clips[0].position = 41_000
    model.release()
    model.load()
    assertEquals(41_000, model.state.value.audio!!.position)
    videos.failure = FileFailed(BoardError.Unreachable)
    model.load()
    videos.failure = null
    model.load()
    assertEquals(41_000, model.state.value.audio!!.position)
  }

  @Test
  fun playStillOpensAfterThePageCouldNotBeReadAgainAndWaitsWhileItIsRead() = runBlocking {
    val board = ClipBoard { clip("video", 40_000_000, "clip one.mp4") }
    val model = DocModel(FLEET, "reports/clip one.mp4", board, files = unused, videoOpener = videos)
    model.load()
    model.release()
    board.answer = { throw BoardError.Unreachable }
    model.load()
    model.start()
    assertEquals(2, videos.clips.size)
    assertTrue(videos.clips[1].running)
    val entered = CountDownLatch(1)
    val gate = CountDownLatch(1)
    board.answer = {
      entered.countDown()
      gate.await(5, TimeUnit.SECONDS)
      clip("video", 40_000_000, "clip one.mp4")
    }
    val reading = GlobalScope.launch(Dispatchers.IO) { model.load() }
    assertTrue(entered.await(5, TimeUnit.SECONDS))
    model.release()
    model.start()
    gate.countDown()
    reading.join()
    assertEquals(3, videos.clips.size)
    assertTrue(videos.clips.none { it.running && !it.released })
    assertFalse(model.state.value.audio!!.loading)
  }

  @Test
  fun aFinishedVideoStartsFromTheBeginning() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.events!!.ended()
    assertEquals(90_000, model.state.value.audio!!.position)
    model.start()
    assertEquals(0, model.state.value.audio!!.position)
    assertTrue(model.state.value.audio!!.playing)
  }

  @Test
  fun seekAndTickMoveThePosition() = runBlocking {
    val model = model()
    model.load()
    model.start()
    videos.clips[0].position = 3000
    model.tick()
    assertEquals(3000, model.state.value.audio!!.position)
    model.seek(60_000)
    assertEquals(60_000, model.state.value.audio!!.position)
    assertEquals(listOf(0, 60_000), videos.clips[0].seeks)
  }

  @Test
  fun theSurfaceIsHandedToTheOpenPlayerAndToALaterOne() = runBlocking {
    val model = model()
    val holder = java.lang.reflect.Proxy.newProxyInstance(
      javaClass.classLoader,
      arrayOf(android.view.SurfaceHolder::class.java)
    ) { _, _, _ -> null } as android.view.SurfaceHolder
    model.surface(holder)
    model.load()
    assertEquals(listOf(true), videos.clips[0].shown)
    model.surface(null)
    assertEquals(listOf(true, false), videos.clips[0].shown)
    model.surface(holder)
    model.release()
    model.start()
    assertEquals(listOf(true), videos.clips[1].shown)
  }

  @Test
  fun aLoadThatIsOverTakenReleasesWhatItOpened() {
    val entered = CountDownLatch(1)
    val gate = CountDownLatch(1)
    videos.entered = entered
    videos.gate = gate
    var first = true
    val board = ClipBoard { if (first) clip("video", 10, "a.mp4") else clip("folder", 0, "d") }
    val model = DocModel(FLEET, "reports/a.mp4", board, files = unused, videoOpener = videos)
    val worker = Thread { runBlocking { model.load() } }
    worker.start()
    assertTrue(entered.await(5, TimeUnit.SECONDS))
    first = false
    runBlocking { model.load() }
    gate.countDown()
    worker.join(5000)
    assertEquals(1, videos.clips.size)
    assertTrue(videos.clips[0].released)
    assertEquals("folder", model.state.value.node?.kind)
    assertNull(model.state.value.audio)
  }

  @Test
  fun clearingTheModelDuringALoadReleasesWhatTheLoadOpens() {
    val entered = CountDownLatch(1)
    val gate = CountDownLatch(1)
    videos.entered = entered
    videos.gate = gate
    val model = model()
    val worker = Thread { runBlocking { model.load() } }
    worker.start()
    assertTrue(entered.await(5, TimeUnit.SECONDS))
    model.onCleared()
    gate.countDown()
    worker.join(5000)
    assertEquals(1, videos.clips.size)
    assertTrue(videos.clips[0].released)
  }

  @Test
  fun leavingDuringAReopenDoesNotPlayInTheBackground() {
    val model = model()
    runBlocking {
      model.load()
      model.release()
    }
    val entered = CountDownLatch(1)
    val gate = CountDownLatch(1)
    videos.entered = entered
    videos.gate = gate
    val job = GlobalScope.launch(Dispatchers.Default) { model.start() }
    assertTrue(entered.await(5, TimeUnit.SECONDS))
    model.release()
    gate.countDown()
    runBlocking { job.join() }
    assertEquals(2, videos.clips.size)
    assertFalse(videos.clips[1].running)
    assertTrue(videos.clips[1].released)
    assertFalse(model.state.value.audio!!.playing)
  }

  @Test
  fun aStaleAnswerAfterLeavingForAnotherFileIsDropped() {
    val entered = CountDownLatch(1)
    val gate = CountDownLatch(1)
    val model = model()
    runBlocking { model.load() }
    runBlocking { model.release() }
    videos.entered = entered
    videos.gate = gate
    val job = GlobalScope.launch(Dispatchers.Default) { model.start() }
    assertTrue(entered.await(5, TimeUnit.SECONDS))
    videos.gate = null
    runBlocking { model.load() }
    gate.countDown()
    runBlocking { job.join() }
    assertFalse(videos.clips[1].released)
    assertTrue(videos.clips[2].released)
    assertFalse(model.state.value.audio!!.playing)
  }

  private class Blocks(val size: Long) {
    val asked = CopyOnWriteArrayList<Pair<Long, Long>>()
    val body = ByteArray(size.toInt()) { (it % 251).toByte() }

    fun fetch(from: Long, to: Long): ByteArray? {
      asked += from to to
      if (from >= body.size) return ByteArray(0)
      val end = minOf(to, body.size - 1L)
      return body.copyOfRange(from.toInt(), end.toInt() + 1)
    }
  }

  @Test
  fun aBlockIsFetchedForItsRangeAndCachedUntilTheReadMovesOutOfIt() {
    val blocks = Blocks(STREAM_BLOCK * 2L + 100)
    val reader = RangedReader(blocks.size, ahead = 0) { from, to -> blocks.fetch(from, to) }
    val out = ByteArray(1000)
    assertEquals(1000, reader.read(10, out, 0, 1000))
    assertEquals(blocks.body.copyOfRange(10, 1010).toList(), out.toList())
    assertEquals(listOf(0L to STREAM_BLOCK.toLong() - 1), blocks.asked)
    assertEquals(1000, reader.read(2000, out, 0, 1000))
    assertEquals(1, blocks.asked.size)
    assertEquals(100, reader.read(STREAM_BLOCK * 2L, out, 0, 1000))
    assertEquals(2, blocks.asked.size)
    assertEquals(STREAM_BLOCK * 2L to STREAM_BLOCK * 2L + 99, blocks.asked[1])
  }

  @Test
  fun aNullOrShortAnswerIsRefusedAndRemembered() {
    val answers = listOf<(Long, Long) -> ByteArray?>(
      { _, _ -> null },
      { _, to -> ByteArray((to + 1).toInt() - 1) },
      { _, to -> ByteArray((to + 1).toInt() + 1) }
    )
    for (answer in answers) {
      val reader = RangedReader(1000) { from, to -> answer(from, to) }
      try {
        reader.read(0, ByteArray(10), 0, 10)
        throw AssertionError("expected a refusal")
      } catch (_: IOException) {}
      assertNotNull(reader.broke)
    }
  }

  @Test
  fun readsOutsideTheFileAnswerEndOfFileWithoutAFetch() {
    var asked = 0
    val reader =
      RangedReader(10) { _, _ ->
        asked++
        throw AssertionError("a read outside the file must not fetch")
      }
    assertEquals(-1, reader.read(10, ByteArray(1), 0, 1))
    assertEquals(-1, reader.read(-1, ByteArray(1), 0, 1))
    assertEquals(0, asked)
    assertNull(reader.broke)
  }

  @Test
  fun aClosedReaderDropsItsBlockAndRefusesMoreReads() {
    var asked = 0
    val reader =
      RangedReader(5000) { _, to ->
        asked++
        ByteArray((to + 1).toInt())
      }
    reader.read(0, ByteArray(10), 0, 10)
    reader.close()
    try {
      reader.read(0, ByteArray(10), 0, 10)
      throw AssertionError("expected a refusal")
    } catch (_: IOException) {}
    assertEquals(1, asked)
  }

  @Test
  fun closeDoesNotWaitForAStalledFetchAndTheReadFailsCleanly() {
    val started = CountDownLatch(1)
    val release = CountDownLatch(1)
    val reader =
      RangedReader(1000) { _, to ->
        started.countDown()
        release.await(30, TimeUnit.SECONDS)
        ByteArray((to + 1).toInt())
      }
    val failure = CopyOnWriteArrayList<Throwable>()
    val worker =
      Thread {
        try {
          reader.read(0, ByteArray(10), 0, 10)
        } catch (error: IOException) {
          failure += error
        }
      }
    worker.isDaemon = true
    worker.start()
    assertTrue(started.await(5, TimeUnit.SECONDS))
    val closer = Thread { reader.close() }
    closer.isDaemon = true
    closer.start()
    closer.join(2000)
    assertFalse("close waited for the fetch", closer.isAlive)
    worker.join(5000)
    assertFalse("the stalled read never ended", worker.isAlive)
    assertEquals(1, failure.size)
    assertNotNull(reader.broke)
    release.countDown()
  }

  @Test
  fun aReadAfterCloseFetchesNothing() {
    var asked = 0
    val reader =
      RangedReader(100) { _, _ ->
        asked++
        throw IOException("must not fetch")
      }
    reader.close()
    try {
      reader.read(0, ByteArray(10), 0, 10)
      throw AssertionError("expected a refusal")
    } catch (_: IOException) {}
    assertEquals(0, asked)
  }

  @Test
  fun closingDropsTheCachedBlocks() {
    val reader = RangedReader(100) { _, to -> ByteArray((to + 1).toInt()) }
    assertEquals(10, reader.read(0, ByteArray(10), 0, 10))
    reader.close()
    assertBlockDropped(reader)
  }

  @Test
  fun aBlockWhoseEarlyReadFailedIsAskedAgain() {
    val blocks = Blocks(3L * STREAM_BLOCK)
    val asked = AtomicInteger()
    val reader =
      RangedReader(blocks.size, ahead = 1) { from, to ->
        if (from == STREAM_BLOCK.toLong() && asked.incrementAndGet() == 1) null else blocks.fetch(from, to)
      }
    val buffer = ByteArray(1)
    reader.read(0, buffer, 0, 1)
    val early = (field(reader, "blocks") as Map<*, *>)[1L] as FutureTask<*>
    runCatching { early.get(5, TimeUnit.SECONDS) }
    assertEquals(1, reader.read(STREAM_BLOCK.toLong(), buffer, 0, 1))
    assertEquals(blocks.body[STREAM_BLOCK], buffer[0])
    assertEquals(2, asked.get())
    reader.close()
  }

  private fun field(reader: RangedReader, name: String) =
    RangedReader::class.java.getDeclaredField(name).apply { isAccessible = true }.get(reader)

  private fun assertBlockDropped(reader: RangedReader) {
    assertEquals(0, (field(reader, "blocks") as Map<*, *>).size)
  }

  @Test
  fun closeBeforeReleasingThePlayerSoAStalledFetchEndsFirst() {
    val order = mutableListOf<String>()
    val reader = Closeable { order += "reader" }
    releaseStream(reader) { order += "player" }
    assertEquals(listOf("reader", "player"), order)
  }

  @Test
  fun releaseThePlayerEvenWhenClosingTheReaderThrows() {
    val order = mutableListOf<String>()
    val reader =
      Closeable {
        order += "reader"
        throw IOException("close failed")
      }
    try {
      releaseStream(reader) { order += "player" }
      throw AssertionError("expected the close failure")
    } catch (error: IOException) {
      assertEquals("close failed", error.message)
    }
    assertEquals(listOf("reader", "player"), order)
  }

  @Test
  fun theVideoSurfaceKeepsTheScreenOnWhilePlaying() {
    val source = File("src/main/java/io/github/atqamz/handcompanion/DocVideo.kt").readText()
    val surface = source.substringAfter("fun VideoSurface(")
    assertTrue(
      "VideoSurface must keep `update = { it.keepScreenOn = playing }` exactly",
      surface.contains("update = { it.keepScreenOn = playing }"),
    )
  }
}
