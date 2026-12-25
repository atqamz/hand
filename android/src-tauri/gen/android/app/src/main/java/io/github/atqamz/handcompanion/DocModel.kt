package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import android.view.SurfaceHolder
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.io.IOException
import java.io.OutputStream
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable

const val DOC_LINES = 500
const val IMAGE_LIMIT = MAX_UPLOAD_BYTES
const val FIND_WINDOWS = 8

@Serializable
data class DocEntry(
  val name: String,
  val path: String,
  val kind: String = "file",
  val label: String = "",
  val dir: Boolean = false,
  val size: Long? = null,
  val refused: String? = null
)

@Serializable
data class DocNode(
  val path: String,
  val name: String,
  val kind: String,
  val text: Boolean = false,
  val size: Long = 0,
  val entries: List<DocEntry> = emptyList(),
  val page: Int = 1,
  val pages: Int = 1,
  val total: Int = 0
)

@Serializable data class DocCut(val line: Int, val bytes: Int)

@Serializable
data class DocWindow(
  val from: Int = 1,
  val lines: List<String> = emptyList(),
  val cut: List<DocCut> = emptyList(),
  val next: Int? = null
)

data class DocFind(
  val query: String,
  val hits: List<Int> = emptyList(),
  val at: Int = -1,
  val problem: String? = null
)

data class DocJump(val line: Int, val id: Int)

data class DocNotice(val title: String, val detail: String, val retry: Boolean = false)

data class Playback(
  val playing: Boolean = false,
  val position: Int = 0,
  val duration: Int = 0,
  val error: String? = null,
  val width: Int = 0,
  val height: Int = 0,
  val loading: Boolean = false,
  val retry: Boolean = false,
  val muted: Boolean = false,
  val fullscreen: Boolean = false
)

data class DocState(
  val node: DocNode? = null,
  val blocks: List<MdBlock> = emptyList(),
  val links: Map<String, String> = emptyMap(),
  val source: String? = null,
  val image: ByteArray? = null,
  val audio: Playback? = null,
  val html: String? = null,
  val rendered: Boolean = true,
  val pdfPages: Int = 0,
  val notice: DocNotice? = null,
  val wrap: Boolean = true,
  val first: Int = 1,
  val find: DocFind? = null,
  val jump: DocJump? = null,
  val goLine: Int? = null,
  val goProblem: String? = null,
  val copyProblem: String? = null,
  val lines: List<String> = emptyList(),
  val next: Int? = null,
  val paging: Boolean = false,
  val loading: Boolean = true,
  val problem: String? = null,
  val moreProblem: String? = null,
  val refused: String? = null,
  val tooOld: Boolean = false,
  val unpaired: Boolean = false
)

enum class DocBody {
  Loading,
  Unpaired,
  TooOld,
  Refused,
  Failed,
  Folder,
  Markdown,
  Text,
  Image,
  ImageTooLarge,
  Audio,
  Video,
  Html,
  Pdf,
  MediaNotice,
  Notice
}

private val TEXT_KINDS = setOf("text", "csv", "tsv")

fun docBody(state: DocState): DocBody {
  val node = state.node
  return when {
    state.unpaired -> DocBody.Unpaired
    state.refused != null -> DocBody.Refused
    state.tooOld -> DocBody.TooOld
    node == null -> if (state.problem != null) DocBody.Failed else DocBody.Loading
    node.kind == "folder" -> DocBody.Folder
    node.kind == "markdown" -> DocBody.Markdown
    node.kind == "image" ->
      when {
        state.image != null -> DocBody.Image
        node.size > IMAGE_LIMIT -> DocBody.ImageTooLarge
        else -> DocBody.Failed
      }
    node.kind == "html" ->
      when {
        state.html != null && state.rendered -> DocBody.Html
        node.text -> DocBody.Text
        else -> DocBody.Notice
      }
    state.notice != null -> DocBody.MediaNotice
    node.kind == "audio" -> if (state.audio != null) DocBody.Audio else DocBody.Failed
    node.kind == "video" -> if (state.audio != null) DocBody.Video else DocBody.Failed
    node.kind == "pdf" -> if (state.pdfPages > 0) DocBody.Pdf else DocBody.Failed
    node.text && node.kind in TEXT_KINDS -> DocBody.Text
    else -> DocBody.Notice
  }
}

fun docSize(bytes: Long): String =
  when {
    bytes < 1024 -> "$bytes B"
    bytes < 1024 * 1024 -> "${bytes / 1024} KB"
    else -> "%.1f MB".format(java.util.Locale.ROOT, bytes / 1048576.0)
  }

private val BIDI = 0x202A..0x202E

fun docLine(line: String): String =
  buildString(line.length) {
    for (c in line) {
      when {
        c == '\t' -> append("    ")
        c.code < 0x20 -> append((0x2400 + c.code).toChar())
        c.code == 0x7f -> append('␡')
        c.code in BIDI || c.code in 0x2066..0x2069 -> append('�')
        else -> append(c)
      }
    }
  }

fun docMatches(line: String, query: String): List<IntRange> {
  if (query.isEmpty()) return emptyList()
  val found = ArrayList<IntRange>()
  var at = line.indexOf(query, 0, ignoreCase = true)
  while (at >= 0) {
    found += at until at + query.length
    at = line.indexOf(query, at + query.length, ignoreCase = true)
  }
  return found
}

fun docHits(first: Int, lines: List<String>, query: String): List<Int> =
  if (query.isEmpty()) emptyList()
  else lines.indices.filter { lines[it].contains(query, ignoreCase = true) }.map { first + it }

private fun DocFind.over(first: Int, lines: List<String>): DocFind {
  val now = docHits(first, lines, query)
  val kept = hits.getOrNull(at)?.let(now::indexOf)?.takeIf { it >= 0 }
  return copy(hits = now, at = kept ?: if (now.isEmpty()) -1 else 0)
}

private fun DocState.focus(at: Int): DocState {
  val find = find ?: return this
  return copy(find = find.copy(at = at), jump = DocJump(find.hits[at], (jump?.id ?: 0) + 1))
}

private fun fileProblem(error: BoardError, again: String = "Retry"): String =
  when (error) {
    BoardError.TimedOut,
    BoardError.Lost,
    BoardError.Unreachable,
    BoardError.BoardNotRunning,
    BoardError.NoHost,
    BoardError.Busy -> "${historyProblem(error)} Check the host, then $again."
    BoardError.TooLarge -> "It is too large to read here. Open it on the host."
    is BoardError.NotFound -> "There is no file at this path now. Go back, or $again later."
    else -> historyProblem(error)
  }

private fun unread(node: DocNode, error: BoardError) =
  if (error == BoardError.Unpaired) DocState(node = node, unpaired = true)
  else DocState(node = node, problem = fileProblem(error))

private fun docLines(window: DocWindow): List<String> {
  val cuts = window.cut.associate { it.line to it.bytes }
  return window.lines.mapIndexed { index, line ->
    val left = cuts[window.from + index]
    if (left == null) docLine(line) else docLine(line) + " … $left more bytes"
  }
}

fun interface FileRange {
  fun range(fleet: String, route: String, from: Long, to: Long): ByteArray
}

object CoreRanges : FileRange {
  override fun range(fleet: String, route: String, from: Long, to: Long): ByteArray =
    fileBytes(Core.range(fleet, route, from, to))
}

class DocModel(
  private val fleetId: String,
  private val path: String,
  transport: Transport,
  io: CoroutineDispatcher = Dispatchers.IO,
  private val files: FileSource = CoreFiles,
  private val audioOpener: AudioOpener = PlatformAudio,
  private val videoOpener: VideoOpener = PlatformVideo,
  private val pdfOpener: PdfOpener = PdfOpener { throw IOException("No PDF renderer.") },
  private val ranges: FileRange = CoreRanges,
  private val focus: AudioFocus = NoAudioFocus
) : ViewModel() {
  private val mutableState = MutableStateFlow(DocState())
  val state: StateFlow<DocState> = mutableState

  private val client = BoardClient(fleetId, transport, io)
  private val generation = AtomicInteger()
  private val fetch = io

  fun retry() {
    viewModelScope.launch { load(mutableState.value.node?.page ?: 1) }
  }

  fun page(page: Int) {
    viewModelScope.launch { load(page) }
  }

  fun more() {
    viewModelScope.launch { loadMore() }
  }

  fun find(query: String) {
    viewModelScope.launch { search(query) }
  }

  fun step(forward: Boolean) {
    viewModelScope.launch { move(forward) }
  }

  fun goTo(line: Int) {
    viewModelScope.launch { jumpTo(line) }
  }

  fun earlier() {
    viewModelScope.launch { loadEarlier() }
  }

  fun toggleWrap() = mutableState.update { it.copy(wrap = !it.wrap) }

  fun closeFind() {
    generation.incrementAndGet()
    mutableState.update { it.copy(find = null, paging = false) }
  }

  suspend fun load(page: Int = 1) {
    val mine = generation.incrementAndGet()
    release()
    closePdf()
    mutableState.value.audio?.let { resume = it.position }
    mutableState.update {
      it.copy(
        loading = true,
        problem = null,
        refused = null,
        tooOld = false,
        unpaired = false,
        paging = false,
        audio = it.audio?.copy(loading = true, error = null, retry = false)
      )
    }
    try {
      val node = client.doc(path, page).data
      val shown =
        try {
          when {
            node.kind == "folder" -> DocState(node = node)
            node.kind == "markdown" -> {
              val source = client.docRaw(path)
              val read = markdownDocument(source, path)
              DocState(node = node, blocks = read.blocks, links = read.links, source = source)
            }
            node.text && node.kind in TEXT_KINDS -> {
              val window = client.docWindow(path, 1).data
              DocState(node = node, lines = docLines(window), next = window.next)
            }
            node.kind == "image" && node.size <= IMAGE_LIMIT -> image(node)
            node.kind == "audio" -> audio(node, mine)
            node.kind == "video" -> video(node, mine)
            node.kind == "html" -> html(node)
            node.kind == "pdf" -> pdf(node, mine)
            else -> DocState(node = node)
          }
        } catch (error: FileFailed) {
          unread(node, error.error)
        }
      mutableState.update {
        if (mine != generation.get()) it
        else {
          val audio =
            shown.audio?.let { opened ->
              opened.copy(
                position = resume.coerceAtMost(opened.duration),
                muted = this.muted,
                fullscreen = this.fullscreen
              )
            }
          shown.copy(loading = false, wrap = it.wrap, audio = audio)
        }
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (mine != generation.get()) it
        else failed(it, error).let { held -> held.copy(audio = held.audio?.copy(loading = false)) }
      }
    }
  }

  private suspend fun image(node: DocNode): DocState {
    val bytes = withContext(fetch) { files.file(fleetId, "/api/v1/doc/${docRoute(path)}?raw") }
    return if (bytes == null || bytes.isEmpty()) {
      DocState(node = node, problem = "The image could not be loaded.")
    } else {
      DocState(node = node, image = bytes)
    }
  }

  private suspend fun mediaBytes(node: DocNode): ByteArray? {
    val bytes = withContext(fetch) { files.file(fleetId, "/api/v1/doc/${docRoute(path)}?raw") }
    return bytes?.takeIf { it.isNotEmpty() }
  }

  private fun tooLarge(node: DocNode, what: String, limit: Long = MEDIA_LIMIT) =
    DocState(node = node, notice = tooLargeNotice(node, what, limit))

  private fun tooLargeNotice(node: DocNode, what: String, limit: Long) =
    DocNotice(
      "This $what is too large to show here.",
      "${node.kind} · ${docSize(node.size)}. The limit is ${docSize(limit)}. Open it on the host."
    )

  private suspend fun html(node: DocNode): DocState {
    val window = client.docWindow(path, 1).data
    val source = DocState(node = node, lines = docLines(window), next = window.next)
    if (node.size > HTML_LIMIT) return source.copy(notice = tooLargeNotice(node, "page", HTML_LIMIT))
    val bytes =
      try {
        withContext(fetch) { files.file(fleetId, "/api/v1/doc/${docRoute(path)}?raw&frame") }
      } catch (error: FileFailed) {
        if (error.error == BoardError.Unpaired) return unread(node, error.error)
        return source.copy(
          notice = DocNotice("The preview could not be loaded.", "${fileProblem(error.error)} The source is shown instead.", retry = true)
        )
      }
    return when {
      bytes == null || bytes.isEmpty() ->
        source.copy(notice = DocNotice("The preview could not be loaded.", "The source is shown instead."))
      bytes.size > HTML_LIMIT ->
        source.copy(notice = tooLargeNotice(node.copy(size = bytes.size.toLong()), "page", HTML_LIMIT))
      else -> source.copy(html = htmlPage(String(bytes, Charsets.UTF_8)))
    }
  }

  private suspend fun <T> opening(release: (T) -> Unit, open: () -> T): T {
    var made: T? = null
    try {
      return withContext(fetch) { open().also { made = it } }
    } catch (error: CancellationException) {
      made?.let(release)
      throw error
    }
  }

  private suspend fun audio(node: DocNode, mine: Int): DocState {
    if (node.size > MEDIA_LIMIT) return tooLarge(node, "audio file")
    val bytes = mediaBytes(node) ?: return DocState(node = node, problem = "The audio could not be loaded.")
    if (bytes.size > MEDIA_LIMIT) return tooLarge(node.copy(size = bytes.size.toLong()), "audio file")
    val opened =
      try {
        opening(AudioPlayer::release) { audioOpener.open(bytes, events) }
      } catch (_: IOException) {
        return DocState(
          node = node,
          notice = DocNotice("This audio can't be played here.", "${node.kind} · ${docSize(node.size)}. Open it on the host.")
        )
      }
    val live = currentCoroutineContext().isActive
    if (!adopt(opened, live, mine) { audioOpener.open(bytes, events) }) return DocState(node = node)
    return DocState(node = node, audio = Playback(duration = opened.duration))
  }

  private suspend fun video(node: DocNode, mine: Int): DocState {
    val route = docRoute(path)
    val open = { videoOpener.open(fleetId, route, node.size, events) }
    val opened =
      try {
        opening(AudioPlayer::release, open)
      } catch (_: Unplayable) {
        return DocState(
          node = node,
          notice = DocNotice("This video can't be played here.", "${node.kind} · ${docSize(node.size)}. Open it on the host.")
        )
      } catch (error: FileFailed) {
        return unread(node, error.error)
      } catch (_: IOException) {
        return DocState(node = node, problem = "The video could not be loaded.")
      }
    val live = currentCoroutineContext().isActive
    if (!adopt(opened, live, mine, open)) return DocState(node = node)
    (opened as? VideoPlayer)?.setMuted(muted)
    return DocState(
      node = node,
      audio =
        Playback(
          duration = opened.duration,
          width = opened.width,
          height = opened.height,
          muted = muted,
          fullscreen = fullscreen
        )
    )
  }

  private fun adopt(opened: AudioPlayer, live: Boolean, mine: Int, again: () -> AudioPlayer): Boolean {
    synchronized(media) {
      if (!live || mine != generation.get()) {
        opened.release()
        return false
      }
      player?.release()
      player = opened
      reopen = again
      what = if (opened is VideoPlayer) "video" else "audio"
      (opened as? VideoPlayer)?.display(holder)
    }
    return true
  }

  private suspend fun pdf(node: DocNode, mine: Int): DocState {
    if (node.size > MEDIA_LIMIT) return tooLarge(node, "PDF")
    val bytes = mediaBytes(node) ?: return DocState(node = node, problem = "The PDF could not be loaded.")
    if (bytes.size > MEDIA_LIMIT) return tooLarge(node.copy(size = bytes.size.toLong()), "PDF")
    val opened =
      try {
        opening(PdfPages::close) { pdfOpener.open(bytes) }
      } catch (_: PdfRefused) {
        return DocState(
          node = node,
          notice = DocNotice("This PDF is protected, so it can't be shown here.", "It needs a password.")
        )
      } catch (_: IOException) {
        return DocState(node = node, problem = "The PDF could not be opened.")
      }
    if (opened.count < 1) {
      opened.close()
      return DocState(node = node, problem = "The PDF has no pages.")
    }
    val live = currentCoroutineContext().isActive
    synchronized(media) {
      if (!live || mine != generation.get()) {
        opened.close()
        return DocState(node = node)
      }
      pdf = opened
    }
    return DocState(node = node, pdfPages = opened.count)
  }

  private val media = Any()
  private var player: AudioPlayer? = null
  private var reopen: (() -> AudioPlayer)? = null
  private var what = "audio"
  private var holder: SurfaceHolder? = null
  private var pdf: PdfPages? = null
  private var stops = 0
  private var resume = 0
  private var hasFocus = false
  private var muted = false
  private var fullscreen = false

  private val events =
    object : AudioEvents {
      override fun ended() {
        if (broke() != null) return failed()
        giveFocus()
        mutableState.update {
          it.copy(audio = it.audio?.copy(playing = false, loading = false, position = it.audio.duration))
        }
      }

      override fun failed() {
        val lost = broke()
        releasePlayer()
        if (lost != null) {
          stopped("The $what stopped.", lost)
          return
        }
        mutableState.update {
          it.copy(audio = it.audio?.copy(playing = false, loading = false, error = "The $what stopped with an error."))
        }
      }
    }

  private fun broke() = (synchronized(media) { player } as? VideoPlayer)?.broke

  private fun stopped(lead: String, broke: IOException) {
    val cause = (broke as? FileFailed)?.error
    val step = cause?.let { " " + fileProblem(it, "press Retry") }.orEmpty()
    mutableState.update {
      if (cause == BoardError.Unpaired) it.copy(unpaired = true)
      else it.copy(audio = it.audio?.copy(playing = false, loading = false, retry = true, error = lead + step))
    }
  }

  private fun releasePlayer() {
    val held = synchronized(media) { player.also { player = null } }
    held?.release()
    giveFocus()
  }

  private fun takeFocus(video: Boolean): Boolean {
    if (synchronized(media) { hasFocus }) return true
    if (!focus.hold(video) { pause() }) return false
    synchronized(media) { hasFocus = true }
    return true
  }

  private fun giveFocus() {
    val drop = synchronized(media) { hasFocus.also { hasFocus = false } }
    if (drop) focus.drop()
  }

  private fun closePdf() {
    synchronized(media) { pdf.also { pdf = null } }?.close()
  }

  private fun releaseMedia() {
    releasePlayer()
    synchronized(media) { reopen = null }
    closePdf()
  }

  fun release() {
    val held =
      synchronized(media) {
        stops++
        player
      }
    val at = if (mutableState.value.audio?.playing == true) held?.position else null
    releasePlayer()
    mutableState.update { state ->
      state.copy(audio = state.audio?.copy(playing = false, loading = state.loading, position = at ?: state.audio.position))
    }
  }

  public override fun onCleared() {
    generation.incrementAndGet()
    releaseMedia()
  }

  fun play() {
    viewModelScope.launch { start() }
  }

  suspend fun start() {
    val view = mutableState.value.audio ?: return
    if (mutableState.value.loading || view.loading && !view.playing) return
    var current = synchronized(media) { player }
    if (current == null) {
      val again = synchronized(media) { reopen } ?: return
      val mine = generation.get()
      val epoch = synchronized(media) { stops }
      mutableState.update { it.copy(audio = it.audio?.copy(loading = true, error = null, retry = false)) }
      current =
        try {
          opening(AudioPlayer::release, again)
        } catch (failed: IOException) {
          if (mine == generation.get()) stopped("The $what could not be played.", failed)
          return
        }
      val live = currentCoroutineContext().isActive
      synchronized(media) {
        if (!live || stops != epoch || mine != generation.get() || reopen == null) {
          current.release()
          return
        }
        player = current
        (current as? VideoPlayer)?.let {
          it.setMuted(muted)
          it.display(holder)
        }
      }
    }
    (current as? VideoPlayer)?.setMuted(muted)
    val from = if (view.duration > 0 && view.position >= view.duration) 0 else view.position
    if (!takeFocus(current is VideoPlayer)) {
      mutableState.update { it.copy(audio = it.audio?.copy(playing = false, loading = false)) }
      return
    }
    current.seekTo(from)
    current.start()
    mutableState.update {
      it.copy(audio = it.audio?.copy(playing = true, loading = false, retry = false, position = from, error = null))
    }
  }

  fun surface(next: SurfaceHolder?) {
    synchronized(media) {
      holder = next
      (player as? VideoPlayer)?.display(next)
    }
  }

  fun toggleRendered() = mutableState.update { it.copy(rendered = !it.rendered) }

  fun viewGone() =
    mutableState.update {
      it.copy(
        html = null,
        notice = DocNotice("The preview stopped working.", "The page closed the viewer. The source is shown instead.")
      )
    }

  fun pause() {
    val held = synchronized(media) { player } ?: return
    held.pause()
    val at = held.position
    giveFocus()
    mutableState.update { it.copy(audio = it.audio?.copy(playing = false, loading = false, position = at)) }
  }

  fun toggleMute() {
    muted = !muted
    synchronized(media) { (player as? VideoPlayer)?.setMuted(muted) }
    mutableState.update { it.copy(audio = it.audio?.copy(muted = muted)) }
  }

  fun toggleFullscreen() {
    if (mutableState.value.node?.kind != "video") return
    fullscreen = !fullscreen
    mutableState.update { state ->
      if (state.audio == null) state else state.copy(audio = state.audio.copy(fullscreen = fullscreen))
    }
  }

  fun seek(millis: Int) {
    val held = synchronized(media) { player }
    held?.seekTo(millis)
    mutableState.update { it.copy(audio = it.audio?.copy(position = millis)) }
  }

  fun tick() {
    val held = synchronized(media) { player } ?: return
    val at = held.position
    val loading = (held as? VideoPlayer)?.loading == true
    mutableState.update { state ->
      if (state.audio?.playing == true) state.copy(audio = state.audio.copy(position = at, loading = loading)) else state
    }
  }

  suspend fun render(index: Int, width: Int): Bitmap? {
    val held = synchronized(media) { pdf } ?: return null
    return withContext(fetch) { held.render(index, width) }
  }

  suspend fun loadMore() {
    val mine = generation.get()
    val held = mutableState.value
    val from = held.next ?: return
    if (held.paging) return
    mutableState.update { if (mine == generation.get()) it.copy(paging = true, moreProblem = null) else it }
    try {
      val window = client.docWindow(path, from).data
      mutableState.update {
        if (mine != generation.get()) it
        else {
          val lines = it.lines + docLines(window)
          it.copy(lines = lines, next = window.next, paging = false, find = it.find?.over(it.first, lines))
        }
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (mine != generation.get()) it
        else if (error == BoardError.Unpaired) it.copy(paging = false, unpaired = true)
        else it.copy(paging = false, moreProblem = historyProblem(error))
      }
    }
  }

  suspend fun search(query: String) {
    val mine = generation.incrementAndGet()
    val held = mutableState.value
    val hits = docHits(held.first, held.lines, query)
    mutableState.update {
      val searched = it.copy(paging = false, find = DocFind(query, hits, if (hits.isEmpty()) -1 else 0))
      if (hits.isEmpty()) searched else searched.focus(0)
    }
    if (hits.isEmpty() && query.isNotEmpty()) scan(mine, 0)
  }

  suspend fun move(forward: Boolean) {
    val held = mutableState.value
    val find = held.find ?: return
    val count = find.hits.size
    when {
      count == 0 && held.next == null -> return
      forward && find.at + 1 < count -> mutableState.update { it.focus(find.at + 1) }
      forward && held.next != null -> scan(generation.incrementAndGet(), count)
      forward -> mutableState.update { it.focus(0) }
      count > 0 -> mutableState.update { it.focus(if (find.at <= 0) count - 1 else find.at - 1) }
    }
  }

  private suspend fun scan(mine: Int, past: Int) {
    repeat(FIND_WINDOWS) {
      val from = mutableState.value.next ?: return
      if (mine != generation.get()) return
      mutableState.update {
        if (mine == generation.get()) it.copy(paging = true, find = it.find?.copy(problem = null)) else it
      }
      try {
        val window = client.docWindow(path, from).data
        mutableState.update {
          if (mine != generation.get()) it
          else {
            val lines = it.lines + docLines(window)
            val find = it.find?.over(it.first, lines)
            val grown = find != null && find.hits.size > past
            val next = it.copy(lines = lines, next = window.next, paging = false, find = find)
            if (grown) next.focus(past) else next
          }
        }
      } catch (error: BoardError) {
        mutableState.update {
          if (mine != generation.get()) it
          else if (error == BoardError.Unpaired) it.copy(paging = false, unpaired = true)
          else it.copy(paging = false, find = it.find?.copy(problem = historyProblem(error)))
        }
        return
      }
      if (mine != generation.get() || (mutableState.value.find?.hits?.size ?: 0) > past) return
    }
  }

  suspend fun jumpTo(line: Int) {
    val held = mutableState.value
    if (line < 1) {
      mutableState.update { it.copy(goLine = line, goProblem = "Line numbers start at 1.") }
      return
    }
    if (line >= held.first && line < held.first + held.lines.size) {
      mutableState.update {
        it.copy(goLine = line, goProblem = null, jump = DocJump(line, (it.jump?.id ?: 0) + 1))
      }
      return
    }
    val mine = generation.incrementAndGet()
    mutableState.update { it.copy(goLine = line, goProblem = null, paging = true) }
    try {
      val window = client.docWindow(path, line).data
      mutableState.update {
        when {
          mine != generation.get() -> it
          else -> {
            val lines = docLines(window)
            it.copy(
              lines = lines,
              first = line,
              next = window.next,
              paging = false,
              moreProblem = null,
              find = it.find?.over(line, lines),
              jump = DocJump(line, (it.jump?.id ?: 0) + 1)
            )
          }
        }
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (mine != generation.get()) it
        else if (error == BoardError.Unpaired) it.copy(paging = false, unpaired = true)
        else it.copy(paging = false, goProblem = historyProblem(error))
      }
    }
  }

  suspend fun loadEarlier() {
    val mine = generation.get()
    val held = mutableState.value
    if (held.first <= 1 || held.paging) return
    val from = maxOf(1, held.first - DOC_LINES)
    mutableState.update { if (mine == generation.get()) it.copy(paging = true, moreProblem = null) else it }
    try {
      val target = held.first
      var cursor = from
      val got = mutableListOf<String>()
      while (cursor < target) {
        val window = client.docWindow(path, cursor, target - cursor).data
        val part = docLines(window)
        val next = window.next
        if (part.isEmpty() || next == null || next <= cursor || next > target) {
          mutableState.update {
            if (mine == generation.get()) it.copy(paging = false, moreProblem = "Earlier lines could not be read.")
            else it
          }
          return
        }
        got += part
        cursor = next
      }
      mutableState.update {
        if (mine != generation.get()) it
        else {
          val lines = got + it.lines
          it.copy(lines = lines, first = from, paging = false, find = it.find?.over(from, lines))
        }
      }
    } catch (error: BoardError) {
      mutableState.update {
        if (mine != generation.get()) it
        else if (error == BoardError.Unpaired) it.copy(paging = false, unpaired = true)
        else it.copy(paging = false, moreProblem = historyProblem(error))
      }
    }
  }

  suspend fun copyTo(out: OutputStream): String? {
    val loaded = mutableState.value.node ?: return "There is no file to copy."
    val fresh =
      try {
        withContext(fetch) { client.doc(path, loaded.page).data }
      } catch (error: BoardError) {
        return fileProblem(error)
      } catch (error: FileFailed) {
        return fileProblem(error.error)
      }
    val size = fresh.size
    if (size <= 0L) return null
    val reader = RangedReader(size) { from, to -> ranges.range(fleetId, docRoute(path), from, to) }
    return try {
      withContext(fetch) {
        val buffer = ByteArray(STREAM_BLOCK)
        var at = 0L
        while (at < size) {
          val want = minOf(buffer.size.toLong(), size - at).toInt()
          val read = reader.read(at, buffer, 0, want)
          if (read <= 0) throw IOException("The file ended early.")
          out.write(buffer, 0, read)
          at += read
        }
        out.flush()
        null
      }
    } catch (error: FileFailed) {
      "The file could not be read. ${fileProblem(error.error, "try again")}"
    } catch (_: IOException) {
      "The file could not be copied."
    } finally {
      reader.close()
    }
  }

  suspend fun contents(): String? {
    val held = mutableState.value
    held.source?.let { return it }
    return try {
      client.docRaw(path).also { mutableState.update { state -> state.copy(copyProblem = null) } }
    } catch (error: BoardError) {
      val problem =
        if (error == BoardError.TooLarge) "The file is too large to copy here." else historyProblem(error)
      mutableState.update { it.copy(copyProblem = problem) }
      null
    }
  }

  private fun failed(held: DocState, error: BoardError): DocState {
    val base = held.copy(loading = false)
    return when {
      error == BoardError.Unpaired -> base.copy(unpaired = true)
      error is BoardError.Other && error.code == null && error.status in listOf(404, 405) ->
        base.copy(tooOld = true)
      error is BoardError.Forbidden ||
        error is BoardError.NotFound ||
        error is BoardError.Conflict ||
        error is BoardError.BadRequest ->
        base.copy(refused = error.message?.takeIf(String::isNotBlank) ?: "The Board does not show $path.")
      else -> base.copy(problem = historyProblem(error))
    }
  }
}
