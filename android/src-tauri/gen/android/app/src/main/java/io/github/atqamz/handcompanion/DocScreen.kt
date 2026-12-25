package io.github.atqamz.handcompanion

import android.app.Activity
import android.graphics.Bitmap
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculateCentroid
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.withStyle
import androidx.compose.foundation.background
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat

@Composable
private fun DocMessage(title: String, detail: String, tone: Tone? = null, actions: @Composable () -> Unit) {
  val hand = LocalHand.current
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text(
      title,
      color = tone?.let(hand::ink) ?: hand.fg,
      textAlign = TextAlign.Center,
      style = type.titleMedium
    )
    Meta(detail)
    actions()
  }
}

private fun docKindName(kind: String) =
  if (kind == "svg") "SVG" else kind.replaceFirstChar { it.titlecase() }

@Composable
private fun DocFileButton(
  label: String,
  icon: ImageVector,
  onClick: () -> Unit,
  modifier: Modifier = Modifier,
  primary: Boolean = false
) {
  val hand = LocalHand.current
  if (primary) {
    Button(
      onClick,
      modifier.heightIn(min = 48.dp),
      shape = MaterialTheme.shapes.medium,
      contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp)
    ) {
      val tint = LocalContentColor.current
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(icon, null, Modifier.size(16.dp), tint = tint)
        Text(label, color = tint, textAlign = TextAlign.Center, style = type.bodyMedium)
      }
    }
  } else {
    OutlinedButton(
      onClick,
      modifier.heightIn(min = 48.dp),
      shape = MaterialTheme.shapes.medium,
      border = BorderStroke(1.dp, hand.lineStrong),
      contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp)
    ) {
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Icon(icon, null, Modifier.size(16.dp), tint = hand.fg)
        Text(label, color = hand.fg, textAlign = TextAlign.Center, style = type.bodyMedium)
      }
    }
  }
}

@Composable
private fun DocNoViewer(node: DocNode, tools: DocTools) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxSize()) {
    BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
      val compact = maxHeight < 200.dp
      val gap = if (compact) 2.dp else 8.dp
      val vertical = if (compact) 4.dp else 32.dp
      val iconSize = if (compact) 28.dp else 48.dp
      Column(
        Modifier.fillMaxWidth()
          .verticalScroll(rememberScrollState())
          .heightIn(min = maxHeight)
          .padding(horizontal = 32.dp, vertical = vertical),
        verticalArrangement = Arrangement.spacedBy(gap, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally
      ) {
        Icon(HandIcons.File, null, Modifier.size(iconSize), tint = hand.muted)
        Text(
          "Hand has no viewer for this file",
          color = hand.fg,
          textAlign = TextAlign.Center,
          style = type.titleMedium
        )
        Meta("${docKindName(node.kind)} file · ${docSize(node.size)}")
      }
    }
    HorizontalDivider(color = hand.line)
    Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
      DocFileButton(
        "Open with another app",
        HandIcons.OpenOut,
        tools.openWith,
        Modifier.fillMaxWidth(),
        primary = true
      )
      Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        DocFileButton("Save to phone", HandIcons.Save, tools.save, Modifier.weight(1f))
        DocFileButton("Share", HandIcons.Share, tools.share, Modifier.weight(1f))
      }
      DocFileButton(
        "Copy the path on the host",
        HandIcons.Copy,
        tools.copyPath,
        Modifier.fillMaxWidth()
      )
    }
  }
}

@Composable
private fun DocStale(text: String, onRetry: () -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .padding(16.dp, 8.dp)
      .semantics { liveRegion = LiveRegionMode.Polite },
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Text(text, Modifier.weight(1f), color = hand.ink(Tone.Wait), style = type.bodySmall)
    Action("Retry", onRetry)
  }
}

@Composable
private fun DocFolder(node: DocNode, onPage: (Int) -> Unit, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
    if (node.entries.isEmpty()) {
      item(key = "empty") {
        Text("This folder is empty.", Modifier.padding(16.dp), color = hand.muted, style = type.bodyMedium)
      }
    }
    itemsIndexed(node.entries, key = { _, entry -> "entry:${entry.path}" }) { _, entry ->
      val open = entry.refused == null
      Column {
        Row(
          Modifier.fillMaxWidth()
            .clickable(enabled = open) { onTarget(docTarget(entry.path)) }
            .heightIn(min = 52.dp)
            .padding(16.dp, 8.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
          Chip(entry.label.ifEmpty { "FILE" }, Tone.Neutral, 20)
          Column(Modifier.weight(1f)) {
            Text(
              entry.name,
              maxLines = 2,
              overflow = TextOverflow.Ellipsis,
              color = if (open) hand.fg else hand.muted,
              style = type.bodyLarge
            )
            entry.refused?.let { Meta(it) }
              ?: entry.size?.let { Meta(docSize(it)) }
          }
          if (open) RowChevron()
        }
        HorizontalDivider(color = hand.line)
      }
    }
    if (node.pages > 1) {
      item(key = "pager") {
        Row(
          Modifier.fillMaxWidth().padding(16.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.spacedBy(12.dp)
        ) {
          Action("Previous", { onPage(node.page - 1) }, enabled = node.page > 1)
          Meta("Page ${node.page} of ${node.pages}")
          Action("Next", { onPage(node.page + 1) }, enabled = node.page < node.pages)
        }
      }
    }
  }
}

@Composable
private fun highlighted(line: String, query: String, current: Boolean): AnnotatedString {
  val hand = LocalHand.current
  val matches = docMatches(line, query)
  if (matches.isEmpty()) return AnnotatedString(line)
  val tone = hand.ink(Tone.Wait).copy(alpha = if (current) 0.75f else 0.35f)
  return buildAnnotatedString {
    var at = 0
    for (range in matches) {
      append(line.substring(at, range.first))
      withStyle(SpanStyle(background = tone)) { append(line.substring(range.first, range.last + 1)) }
      at = range.last + 1
    }
    append(line.substring(at))
  }
}

@Composable
private fun DocText(state: DocState, onMore: () -> Unit, onEarlier: () -> Unit) {
  val hand = LocalHand.current
  val list = rememberLazyListState()
  val across = rememberScrollState()
  val lead = if (state.first > 1) 1 else 0
  LaunchedEffect(state.jump) {
    state.jump?.let { list.scrollToItem((it.line - state.first + lead).coerceAtLeast(0)) }
  }
  val query = state.find?.query.orEmpty()
  val current = state.find?.hits?.getOrNull(state.find.at)
  LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(vertical = 8.dp)) {
    if (state.first > 1) {
      item(key = "earlier") {
        Column(Modifier.fillMaxWidth().padding(16.dp)) {
          Action(
            if (state.paging) "Loading…" else "Show earlier lines",
            onEarlier,
            Modifier.fillMaxWidth(),
            enabled = !state.paging
          )
        }
      }
    }
    if (state.lines.isEmpty()) {
      item(key = "empty") {
        Text("This file is empty.", Modifier.padding(16.dp), color = hand.muted, style = type.bodyMedium)
      }
    }
    itemsIndexed(state.lines, key = { index, _ -> "line:${state.first + index}" }) { index, line ->
      val number = state.first + index
      Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp)) {
        Text(
          "$number",
          Modifier.width(44.dp).padding(end = 8.dp),
          color = hand.muted,
          textAlign = TextAlign.End,
          style = HandMono
        )
        Text(
          highlighted(line, query, number == current),
          if (state.wrap) Modifier.weight(1f) else Modifier.weight(1f).horizontalScroll(across),
          softWrap = state.wrap,
          style = HandMono
        )
      }
    }
    if (state.next != null) {
      item(key = "more") {
        Column(
          Modifier.fillMaxWidth().padding(16.dp),
          verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
          state.moreProblem?.let { Meta(it, hand.ink(Tone.Wait)) }
          Action(
            if (state.paging) "Loading…" else if (state.moreProblem != null) "Retry" else "Show more",
            onMore,
            Modifier.fillMaxWidth(),
            enabled = !state.paging
          )
        }
      }
    }
  }
}

internal const val ZOOM_MAX = 5f
internal const val ZOOM_TAP = 2.5f

internal data class ZoomView(val scale: Float = 1f, val x: Float = 0f, val y: Float = 0f) {
  val zoomed: Boolean get() = scale > 1.001f
}

internal fun clampZoom(view: ZoomView, width: Int, height: Int): ZoomView {
  val scale = view.scale.coerceIn(1f, ZOOM_MAX)
  if (scale <= 1f) return ZoomView()
  if (width <= 0 || height <= 0) return ZoomView(scale, 0f, 0f)
  val maxX = (scale - 1f) * width / 2f
  val maxY = (scale - 1f) * height / 2f
  return ZoomView(scale, view.x.coerceIn(-maxX, maxX), view.y.coerceIn(-maxY, maxY))
}

internal fun doubleTapZoom(view: ZoomView, point: Offset, width: Int, height: Int): ZoomView {
  if (view.zoomed) return ZoomView()
  val scale = ZOOM_TAP.coerceAtMost(ZOOM_MAX)
  val cx = width / 2f
  val cy = height / 2f
  return clampZoom(
    ZoomView(scale, (point.x - cx) * (1f - scale), (point.y - cy) * (1f - scale)),
    width,
    height
  )
}

internal fun pinchZoom(
  view: ZoomView,
  zoom: Float,
  pan: Offset,
  centroid: Offset,
  width: Int,
  height: Int
): ZoomView {
  val old = view.scale.coerceAtLeast(1f)
  val scale = (old * zoom).coerceIn(1f, ZOOM_MAX)
  val actual = scale / old
  val cx = width / 2f
  val cy = height / 2f
  val dx = centroid.x - cx
  val dy = centroid.y - cy
  return clampZoom(
    ZoomView(
      scale,
      view.x * actual + pan.x + dx * (1f - actual),
      view.y * actual + pan.y + dy * (1f - actual)
    ),
    width,
    height
  )
}

internal fun panZoom(view: ZoomView, pan: Offset, width: Int, height: Int): ZoomView =
  clampZoom(view.copy(x = view.x + pan.x, y = view.y + pan.y), width, height)

class ZoomMemory {
  private val saved = mutableStateMapOf<String, ZoomView>()

  internal fun get(key: String): ZoomView = saved[key] ?: ZoomView()

  internal fun set(key: String, view: ZoomView) {
    if (view.zoomed) saved[key] = view else saved.remove(key)
  }

  internal fun reset(key: String) {
    saved.remove(key)
  }
}

@Composable
private fun Zoomable(
  key: String,
  memory: ZoomMemory,
  modifier: Modifier = Modifier,
  inner: Modifier = Modifier,
  content: @Composable () -> Unit
) {
  val hand = LocalHand.current
  val view = memory.get(key)
  var size by remember { mutableStateOf(IntSize.Zero) }
  val gestures =
    Modifier
      .onSizeChanged { next ->
        size = next
        val old = memory.get(key)
        val fitted = clampZoom(old, next.width, next.height)
        if (fitted != old) memory.set(key, fitted)
      }
      .clipToBounds()
      .pointerInput(key) {
        awaitEachGesture {
          awaitFirstDown(requireUnconsumed = false)
          var dragged = false
          var downAt: Offset? = null
          do {
            val event = awaitPointerEvent()
            val pressed = event.changes.filter { it.pressed }
            if (pressed.size >= 2) {
              val zoom = event.calculateZoom()
              val pan = event.calculatePan()
              val centroid = event.calculateCentroid(useCurrent = false)
              if (zoom != 1f || pan != Offset.Zero) {
                memory.set(key, pinchZoom(memory.get(key), zoom, pan, centroid, size.width, size.height))
                event.changes.forEach { if (it.pressed) it.consume() }
              }
              dragged = true
            } else if (pressed.size == 1 && memory.get(key).zoomed) {
              val at = pressed.single().position
              val start = downAt ?: at.also { downAt = it }
              if (dragged || (at - start).getDistance() > viewConfiguration.touchSlop) {
                dragged = true
                val pan = event.calculatePan()
                if (pan != Offset.Zero) {
                  memory.set(key, panZoom(memory.get(key), pan, size.width, size.height))
                  event.changes.forEach { if (it.pressed) it.consume() }
                }
              }
            }
          } while (event.changes.any { it.pressed })
        }
      }
      .pointerInput(key) {
        detectTapGestures(
          onDoubleTap = { point ->
            if (size.width > 0 && size.height > 0) {
              memory.set(key, doubleTapZoom(memory.get(key), point, size.width, size.height))
            }
          }
        )
      }
  Box(modifier) {
    Box(inner.then(gestures)) {
      Box(
        Modifier.graphicsLayer {
          scaleX = view.scale
          scaleY = view.scale
          translationX = view.x
          translationY = view.y
          transformOrigin = TransformOrigin(0.5f, 0.5f)
        }
      ) {
        content()
      }
    }
    Box(Modifier.matchParentSize()) {
      if (view.zoomed) {
        OutlinedButton(
          { memory.reset(key) },
          Modifier.align(Alignment.TopEnd).padding(8.dp).heightIn(min = 48.dp),
          shape = MaterialTheme.shapes.medium,
          border = BorderStroke(1.dp, hand.lineStrong),
          colors = ButtonDefaults.outlinedButtonColors(containerColor = hand.bg),
          contentPadding = PaddingValues(horizontal = 14.dp)
        ) {
          Text("Reset zoom", color = hand.fg, style = type.bodyMedium)
        }
      }
    }
  }
}

@Composable
private fun DocImage(state: DocState, memory: ZoomMemory) {
  val bytes = state.image ?: return
  val bitmap = remember(bytes) { decodePage(bytes) }
  if (bitmap == null) {
    val huge = remember(bytes) { tooManyPixels(bytes) }
    DocMessage(
      if (huge) "This image is too large to show here." else "This image can't be read.",
      if (huge) "It has too many pixels to decode. Open it on the host." else "The file may be damaged. Open it on the host."
    ) {}
  } else {
    Zoomable("image", memory, Modifier.fillMaxSize().padding(16.dp), Modifier.fillMaxSize()) {
      Image(
        bitmap.asImageBitmap(),
        state.node?.name,
        Modifier.fillMaxSize(),
        contentScale = ContentScale.Fit
      )
    }
  }
}

fun clock(millis: Int): String {
  val seconds = millis.coerceAtLeast(0) / 1000
  return "%d:%02d".format(java.util.Locale.ROOT, seconds / 60, seconds % 60)
}

@Composable
private fun DocAudio(state: DocState, tools: DocTools) {
  val hand = LocalHand.current
  val audio = state.audio ?: return
  Column(
    Modifier.fillMaxSize().padding(24.dp),
    verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text(state.node?.name.orEmpty(), color = hand.fg, textAlign = TextAlign.Center, style = type.titleMedium)
    PlayControls(audio, tools)
  }
}

@Composable
private fun DocVideo(state: DocState, tools: DocTools) {
  val audio = state.audio ?: return
  val aspect = if (audio.width > 0 && audio.height > 0) audio.width.toFloat() / audio.height else 16f / 9f
  Column(Modifier.fillMaxSize()) {
    Box(Modifier.weight(1f).fillMaxWidth().background(Color.Black), Alignment.Center) {
      tools.video(audio.playing, Modifier.aspectRatio(aspect))
      if (audio.loading) {
        Text(
          "Loading…",
          Modifier.background(Color.Black).padding(12.dp, 8.dp),
          color = Color.White,
          style = type.bodyMedium
        )
      }
    }
    Box(Modifier.padding(16.dp, 8.dp)) { PlayControls(audio, tools, wide = true) }
  }
}

@Composable
private fun DocHtml(state: DocState, tools: DocTools) {
  val page = state.html ?: return
  Box(Modifier.fillMaxSize().background(Color.White)) { tools.html(page, tools.gone, Modifier.fillMaxSize()) }
}

@Composable
private fun PlayControls(audio: Playback, tools: DocTools, wide: Boolean = false) {
  val hand = LocalHand.current
  LaunchedEffect(audio.playing) {
    while (audio.playing) {
      delay(500)
      tools.tick()
    }
  }
  Column(
    Modifier.fillMaxWidth(),
    verticalArrangement = Arrangement.spacedBy(if (wide) 8.dp else 16.dp),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Slider(
      audio.position.toFloat().coerceIn(0f, maxOf(1, audio.duration).toFloat()),
      { tools.seek(it.toInt()) },
      Modifier.fillMaxWidth().semantics(mergeDescendants = true) { contentDescription = "Position" },
      valueRange = 0f..maxOf(1, audio.duration).toFloat()
    )
    val label = if (audio.playing) "Pause" else if (audio.retry) "Retry" else "Play"
    val act = if (audio.playing) tools.pause else tools.play
    val ready = audio.playing || !audio.loading
    if (wide) {
      val times = "${clock(audio.position)} of ${clock(audio.duration)}"
      Row(
        Modifier.fillMaxWidth().clearAndSetSemantics { contentDescription = times },
        horizontalArrangement = Arrangement.SpaceBetween
      ) {
        Meta(clock(audio.position))
        Meta(clock(audio.duration))
      }
      Row(
        Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically
      ) {
        Button(
          act,
          Modifier.weight(1f).heightIn(min = 48.dp),
          enabled = ready,
          shape = MaterialTheme.shapes.medium,
          contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp)
        ) {
          Text(label, style = type.bodyMedium)
        }
        IconButton(
          tools.mute,
          Modifier.size(48.dp).border(1.dp, hand.lineStrong, MaterialTheme.shapes.medium)
        ) {
          Icon(
            if (audio.muted) HandIcons.Muted else HandIcons.Volume,
            if (audio.muted) "Unmute" else "Mute",
            Modifier.size(20.dp),
            tint = hand.fg
          )
        }
        IconButton(
          tools.fullScreen,
          Modifier.size(48.dp).border(1.dp, hand.lineStrong, MaterialTheme.shapes.medium)
        ) {
          Icon(
            if (audio.fullscreen) HandIcons.FullScreenExit else HandIcons.FullScreen,
            if (audio.fullscreen) "Exit full screen" else "Full screen",
            Modifier.size(20.dp),
            tint = hand.fg
          )
        }
      }
    } else {
      Meta("${clock(audio.position)} / ${clock(audio.duration)}")
      Action(if (ready) label else "Loading…", act, enabled = ready)
    }
    audio.error?.let {
      Box(Modifier.semantics { liveRegion = LiveRegionMode.Polite }) { Meta(it, hand.ink(Tone.Fail)) }
    }
  }
}

@Composable
private fun DocPdf(state: DocState, tools: DocTools, memory: ZoomMemory) {
  val hand = LocalHand.current
  val density = LocalDensity.current
  LazyColumn(
    Modifier.fillMaxSize(),
    contentPadding = PaddingValues(16.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    items(state.pdfPages, key = { "page:$it" }) { index ->
      BoxWithConstraints(Modifier.fillMaxWidth()) {
        val width = with(density) { maxWidth.roundToPx() }
        val bitmap by produceState(tools.drawn(index, width), index, width) { value = value ?: tools.page(index, width) }
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
          val shown = bitmap
          if (shown == null) {
            Box(Modifier.fillMaxWidth().height(240.dp).background(hand.line), Alignment.Center) {
              Meta("Page ${index + 1}")
            }
          } else {
            Zoomable(
              "page:$index",
              memory,
              Modifier.fillMaxWidth(),
              Modifier.widthIn(max = with(density) { shown.width.toDp() }).fillMaxWidth()
            ) {
              Image(
                shown.asImageBitmap(),
                "Page ${index + 1} of ${state.pdfPages}",
                Modifier.fillMaxWidth(),
                contentScale = ContentScale.Fit
              )
            }
          }
          Meta("Page ${index + 1} of ${state.pdfPages}")
        }
      }
    }
  }
}

enum class DocTool {
  Find,
  GoTo
}

class DocTools(
  val find: (String) -> Unit = {},
  val step: (Boolean) -> Unit = {},
  val closeFind: () -> Unit = {},
  val goTo: (Int) -> Unit = {},
  val earlier: () -> Unit = {},
  val wrap: () -> Unit = {},
  val copy: suspend () -> String? = { null },
  val play: () -> Unit = {},
  val pause: () -> Unit = {},
  val seek: (Int) -> Unit = {},
  val tick: () -> Unit = {},
  val page: suspend (Int, Int) -> Bitmap? = { _, _ -> null },
  val drawn: (Int, Int) -> Bitmap? = { _, _ -> null },
  val toggle: () -> Unit = {},
  val gone: () -> Unit = {},
  val leave: () -> Unit = {},
  val video: @Composable (Boolean, Modifier) -> Unit = { _, _ -> },
  val html: @Composable (String, () -> Unit, Modifier) -> Unit = { _, _, _ -> },
  val openWith: () -> Unit = {},
  val save: () -> Unit = {},
  val share: () -> Unit = {},
  val copyPath: () -> Unit = {},
  val mute: () -> Unit = {},
  val fullScreen: () -> Unit = {}
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DocToolbar(
  state: DocState,
  body: DocBody,
  tool: DocTool?,
  onTool: (DocTool?) -> Unit,
  tools: DocTools
) {
  val hand = LocalHand.current
  val clipboard = LocalClipboardManager.current
  val scope = rememberCoroutineScope()
  var copied by remember { mutableStateOf(false) }
  LaunchedEffect(copied) {
    if (copied) {
      delay(1500)
      copied = false
    }
  }
  val text = body == DocBody.Text
  val preview = state.node?.kind == "html" && state.html != null
  if (!text && body != DocBody.Markdown && body != DocBody.Html) return
  FlowRow(
    Modifier.fillMaxWidth().padding(16.dp, 8.dp),
    horizontalArrangement = Arrangement.spacedBy(8.dp),
    verticalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    if (preview) Action(if (state.rendered) "Source" else "Rendered", tools.toggle)
    if (text) {
      Action("Find", { onTool(if (tool == DocTool.Find) null else DocTool.Find) })
      Action("Go to line", { onTool(if (tool == DocTool.GoTo) null else DocTool.GoTo) })
      Action(if (state.wrap) "Wrap: on" else "Wrap: off", tools.wrap)
    }
    Action(
      if (copied) "Copied" else "Copy contents",
      {
        scope.launch {
          tools.copy()?.let {
            clipboard.setText(AnnotatedString(it))
            copied = true
          }
        }
      }
    )
  }
  state.copyProblem?.let {
    Box(Modifier.padding(horizontal = 16.dp)) { Meta(it, hand.ink(Tone.Wait)) }
  }
}

@Composable
private fun DocPanel(state: DocState, tool: DocTool, tools: DocTools, onClose: () -> Unit) {
  val hand = LocalHand.current
  var query by rememberSaveable { mutableStateOf(state.find?.query.orEmpty()) }
  var line by rememberSaveable { mutableStateOf(state.goLine?.toString().orEmpty()) }
  Column(Modifier.fillMaxWidth().padding(16.dp, 4.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
    if (tool == DocTool.Find) {
      OutlinedTextField(
        query,
        { query = it },
        Modifier.fillMaxWidth(),
        placeholder = { Text("Find in this file", color = hand.muted) },
        singleLine = true,
        shape = MaterialTheme.shapes.large,
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        keyboardActions = KeyboardActions(onSearch = { tools.find(query) })
      )
      val find = state.find
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("Find", { tools.find(query) }, enabled = query.isNotEmpty() && !state.paging)
        Action("Previous", { tools.step(false) }, enabled = find != null && find.hits.isNotEmpty())
        Action("Next", { tools.step(true) }, enabled = find != null && (find.hits.isNotEmpty() || state.next != null) && !state.paging)
        Action("Close", { tools.closeFind(); onClose() })
      }
      Meta(
        when {
          state.paging -> "Searching…"
          find == null || find.query.isEmpty() -> ""
          find.problem != null -> find.problem
          find.hits.isEmpty() && state.next != null -> "No match in the ${state.lines.size} lines read. Next keeps looking."
          find.hits.isEmpty() -> "No match."
          else -> "${find.at + 1} of ${find.hits.size}${if (state.next != null) "+" else ""}"
        }
      )
    } else {
      OutlinedTextField(
        line,
        { line = it.filter(Char::isDigit).take(9) },
        Modifier.fillMaxWidth(),
        placeholder = { Text("Line number", color = hand.muted) },
        singleLine = true,
        shape = MaterialTheme.shapes.large,
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Go),
        keyboardActions = KeyboardActions(onGo = { line.toIntOrNull()?.let(tools.goTo) })
      )
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("Go", { line.toIntOrNull()?.let(tools.goTo) }, enabled = line.toIntOrNull() != null && !state.paging)
        Action("Close", onClose)
      }
      Meta(if (state.paging) "Reading…" else state.goProblem.orEmpty(), hand.ink(Tone.Wait))
    }
  }
}

@Composable
private fun DocMarkdown(state: DocState, fleet: String, onTarget: (ThreadTarget) -> Unit) {
  val loader = LocalAttachments.current
  val list = rememberLazyListState()
  val scope = rememberCoroutineScope()
  val page = remember(list) { FigurePage(list, scope) }
  val open: (ThreadTarget) -> Unit = { target ->
    val first = (target as? ThreadTarget.Doc)?.path
    val second = first?.let(state.links::get)
    if (first == null || second == null) onTarget(target)
    else scope.launch { onTarget(ThreadTarget.Doc(loader.firstFile(fleet, listOf(first, second)))) }
  }
  CompositionLocalProvider(LocalFigurePage provides page) {
    LazyColumn(
      Modifier.fillMaxSize().onGloballyPositioned { page.top = it.positionInRoot().y },
      state = list,
      contentPadding = PaddingValues(vertical = 16.dp)
    ) {
      markdown(state.blocks, fleet, open)
    }
  }
}

@Composable
fun DocScreen(
  fleet: String,
  path: String,
  state: DocState,
  onBack: () -> Unit,
  onRetry: () -> Unit,
  onMore: () -> Unit,
  onPage: (Int) -> Unit,
  onTarget: (ThreadTarget) -> Unit,
  tools: DocTools = DocTools(),
  seed: DocTool? = null,
  zoomMemory: ZoomMemory? = null
) {
  val hand = LocalHand.current
  val node = state.node
  val body = docBody(state)
  val file = node != null && node.kind != "folder"
  val full = body == DocBody.Video && node?.kind == "video" && state.audio?.fullscreen == true
  val rememberedZooms = remember(fleet, path) { ZoomMemory() }
  val zooms = zoomMemory ?: rememberedZooms
  val view = LocalView.current
  val window = (view.context as? Activity)?.window
  val orientation = LocalConfiguration.current.orientation
  var tool by rememberSaveable { mutableStateOf(seed) }
  DisposableEffect(tools) { onDispose { tools.leave() } }
  DisposableEffect(window, full, orientation) {
    if (full && window != null) {
      val bars = WindowCompat.getInsetsController(window, view)
      bars.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
      bars.hide(WindowInsetsCompat.Type.systemBars())
    }
    onDispose {
      if (full && window != null) {
        WindowCompat.getInsetsController(window, view).show(WindowInsetsCompat.Type.systemBars())
      }
    }
  }
  Box(Modifier.fillMaxSize().background(if (full) hand.bg else Color.Transparent)) {
    Column(Modifier.fillMaxSize().safeDrawingPadding()) {
      if (!full) {
        Row(
          Modifier.fillMaxWidth().height(56.dp).padding(end = if (file) 4.dp else 16.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
          IconButton(onBack) { Icon(HandIcons.Back, "Back", Modifier.size(20.dp)) }
          Column(Modifier.weight(1f)) {
            Text(
              node?.name ?: path.substringAfterLast('/'),
              maxLines = 1,
              overflow = TextOverflow.Ellipsis,
              style = type.titleMedium
            )
            Text(
              path,
              maxLines = 1,
              overflow = TextOverflow.Ellipsis,
              color = hand.muted,
              style = HandMono
            )
          }
          if (file) {
            Menu(
              listOf(
                "Open with another app" to tools.openWith,
                "Save to phone" to tools.save,
                "Share" to tools.share,
                "Copy the path on the host" to tools.copyPath
              )
            )
          }
        }
        HorizontalDivider(color = hand.line)
        DocToolbar(state, body, tool, { tool = it }, tools)
        if (tool != null && body == DocBody.Text) DocPanel(state, tool!!, tools) { tool = null }
        if (body == DocBody.Text && state.notice != null) {
          val notice = "${state.notice.title} ${state.notice.detail}"
          if (state.notice.retry) DocStale(notice, onRetry)
          else
            Box(Modifier.padding(16.dp, 4.dp).semantics { liveRegion = LiveRegionMode.Polite }) {
              Meta(notice, hand.ink(Tone.Wait))
            }
        }
        if (node != null && state.problem != null && body != DocBody.Failed) DocStale("Showing the last read. ${state.problem}", onRetry)
      }
      Column(Modifier.weight(1f)) {
        when (body) {
          DocBody.Loading -> Loading()
          DocBody.Unpaired ->
            DocMessage("No longer paired", "Pair this Companion again in the Hand window on the host.", Tone.Fail) {}
          DocBody.TooOld ->
            DocMessage("This host cannot show documents", "Update Hand on the host, then try again.") {
              Action("Retry", onRetry)
            }
          DocBody.Refused ->
            DocMessage(state.refused.orEmpty(), "The Board does not show this document.") {
              Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Action("Retry", onRetry)
                Action("Back", onBack)
              }
            }
          DocBody.Failed ->
            DocMessage("Couldn't read ${path.substringAfterLast('/')}.", state.problem.orEmpty()) {
              Action("Retry", onRetry)
            }
          DocBody.Folder -> node?.let { DocFolder(it, onPage, onTarget) }
          DocBody.Markdown -> DocMarkdown(state, fleet, onTarget)
          DocBody.Text -> DocText(state, onMore, tools.earlier)
          DocBody.Image -> DocImage(state, zooms)
          DocBody.ImageTooLarge ->
            DocMessage(
              "This image is too large to show here.",
              "${node?.kind} · ${docSize(node?.size ?: 0)}. The limit is ${docSize(IMAGE_LIMIT)}. Open it on the host."
            ) {}
          DocBody.Audio -> DocAudio(state, tools)
          DocBody.Video -> DocVideo(state, tools)
          DocBody.Html -> DocHtml(state, tools)
          DocBody.Pdf -> DocPdf(state, tools, zooms)
          DocBody.MediaNotice ->
            DocMessage(state.notice?.title.orEmpty(), state.notice?.detail.orEmpty()) {}
          DocBody.Notice -> node?.let { DocNoViewer(it, tools) }
        }
      }
    }
    if (full) {
      Box(
        Modifier.fillMaxSize().safeDrawingPadding().padding(8.dp),
        contentAlignment = Alignment.TopStart
      ) {
        IconButton(
          tools.fullScreen,
          Modifier.size(48.dp).background(Color.Black.copy(alpha = 0.55f), CircleShape)
        ) {
          Icon(HandIcons.Back, "Back", Modifier.size(20.dp), tint = Color.White)
        }
      }
    }
  }
}
