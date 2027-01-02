package io.github.atqamz.handcompanion

import android.content.res.Configuration
import android.provider.Settings
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import java.util.TimeZone
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch

private val FAR_INDENT = 32.dp
private val CHAT_PICTURE_WIDTH = 514.dp

@Composable
private fun Ring(modifier: Modifier = Modifier) {
  Box(modifier.size(8.dp).border(1.dp, LocalHand.current.lineStrong, CircleShape))
}

@Composable
private fun reducedMotion(): Boolean {
  val context = LocalContext.current
  return remember(context) {
    try {
      Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
    } catch (_: Exception) {
      false
    }
  }
}

@Composable
private fun Pulse() {
  val hand = LocalHand.current
  val alpha =
    if (reducedMotion()) 1f
    else {
      val transition = rememberInfiniteTransition(label = "live")
      val value by
        transition.animateFloat(
          initialValue = 1f,
          targetValue = 0.35f,
          animationSpec = infiniteRepeatable(tween(1_000), RepeatMode.Reverse),
          label = "pulse"
        )
      value
    }
  Box(
    Modifier.size(8.dp)
      .clip(CircleShape)
      .background(hand.ink(Tone.Accent).copy(alpha = alpha))
      .semantics { contentDescription = "Live" }
  )
}

@Composable
private fun MessageHead(entry: TimelineEntry, mine: Boolean, zone: TimeZone) {
  val hand = LocalHand.current
  val delivery = deliveryWords(entry, zone)
  Row(
    Modifier.fillMaxWidth().padding(bottom = 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text(
      if (mine) "you" else entry.ref.ifEmpty { "supervisor" },
      color = if (mine) hand.ink(Tone.Accent) else hand.muted,
      fontWeight = FontWeight.SemiBold,
      style = type.bodySmall
    )
    Text(chatClock(entry.at, zone), color = hand.muted, style = type.bodySmall)
    if (!mine && entry.model.isNotEmpty()) {
      Text(entry.model, color = hand.muted, style = type.bodySmall)
    }
    if (mine) {
      Spacer(Modifier.weight(1f))
      if (delivery.isNotEmpty()) Text(delivery, color = hand.muted, style = type.bodySmall)
    }
  }
}

@Composable
private fun SupervisorBubble(
  entry: ChatEntry,
  fleet: String,
  zone: TimeZone,
  onTarget: (ThreadTarget) -> Unit
) {
  val hand = LocalHand.current
  val blocks = remember(entry.entry.text) { markdownWithPictures(entry.entry.text) }
  Box(Modifier.fillMaxWidth().padding(end = FAR_INDENT)) {
    Column(
      Modifier.width(IntrinsicSize.Max)
        .background(hand.card, MaterialTheme.shapes.large)
        .border(1.dp, hand.lineStrong, MaterialTheme.shapes.large)
        .padding(13.dp, 9.dp, 13.dp, 11.dp)
    ) {
      MessageHead(entry.entry, false, zone)
      if (entry.entry.text.isNotEmpty()) MarkdownBody(blocks, fleet, onTarget, CHAT_PICTURE_WIDTH)
    }
  }
}

@Composable
private fun OperatorBubble(
  entry: ChatEntry,
  fleet: String,
  zone: TimeZone,
  onTarget: (ThreadTarget) -> Unit
) {
  val hand = LocalHand.current
  Box(Modifier.fillMaxWidth().padding(start = FAR_INDENT), contentAlignment = Alignment.CenterEnd) {
    Column(
      Modifier.width(IntrinsicSize.Max)
        .background(
          hand.fill(Tone.Accent),
          RoundedCornerShape(
            HandTokenShapes.radiusLG.dp,
            HandTokenShapes.radiusLG.dp,
            HandTokenShapes.radiusSM.dp,
            HandTokenShapes.radiusLG.dp
          )
        )
        .padding(14.dp, 10.dp, 14.dp, 12.dp)
    ) {
      MessageHead(entry.entry, true, zone)
      if (entry.entry.shots.isNotEmpty()) {
        AttachedBody(fleet, entry.entry.text, entry.entry.shots, onTarget)
      } else if (entry.entry.text.isNotEmpty()) {
        Text(shown(entry.entry.text), style = type.bodyMedium)
      }
    }
  }
}

@Composable
private fun HandLine(entry: TimelineEntry, zone: TimeZone, indent: Boolean = false) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().padding(start = if (indent) 16.dp else 0.dp),
    verticalAlignment = Alignment.Top
  ) {
    Ring(Modifier.padding(top = 5.dp))
    Spacer(Modifier.size(8.dp))
    Text(
      handWords(entry.text),
      Modifier.weight(1f, fill = false),
      maxLines = 1,
      overflow = TextOverflow.Ellipsis,
      color = hand.muted,
      style = type.bodySmall
    )
    Spacer(Modifier.size(8.dp))
    Text(chatClock(entry.at, zone), color = hand.muted, style = type.bodySmall)
  }
}

@Composable
private fun WakesLine(
  entry: ChatEntry,
  zone: TimeZone,
  open: Boolean,
  onToggle: () -> Unit
) {
  val hand = LocalHand.current
  val wakes = entry.entry.wakes
  Column {
    Row(
      Modifier.fillMaxWidth().clickable(onClick = onToggle),
      verticalAlignment = Alignment.CenterVertically
    ) {
      Ring()
      Spacer(Modifier.size(8.dp))
      Text("${wakes.size} wakes", color = hand.muted, style = type.bodySmall)
      Spacer(Modifier.size(8.dp))
      Text(
        wakesSpan(wakes, zone),
        color = hand.muted,
        style = type.bodySmall
      )
      Spacer(Modifier.size(4.dp))
      Icon(
        HandIcons.Chevron,
        if (open) "Collapse wakes" else "Expand wakes",
        Modifier.size(14.dp).rotate(if (open) 180f else 0f),
        hand.muted
      )
    }
    if (open) {
      Column(Modifier.padding(top = 6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        wakes.forEach { HandLine(it, zone, indent = true) }
      }
    }
  }
}

@Composable
private fun DayLine(label: String) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().padding(vertical = 2.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    HorizontalDivider(Modifier.weight(1f), color = hand.line)
    Text(
      label,
      Modifier.background(hand.bg, CircleShape)
        .border(1.dp, hand.line, CircleShape)
        .padding(8.dp, 1.dp),
      color = hand.muted,
      style = type.bodySmall
    )
    HorizontalDivider(Modifier.weight(1f), color = hand.line)
  }
}

@Composable
private fun WorkingLine(working: TimelineWorking, live: Boolean, now: Long, zone: TimeZone) {
  val hand = LocalHand.current
  val words = workingWords(working, now, zone)
  val head = "${working.ref} working"
  Row(
    Modifier.fillMaxWidth(),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    if (live) Pulse()
    Text(
      buildAnnotatedString {
        withStyle(SpanStyle(color = hand.fg, fontWeight = FontWeight.SemiBold)) { append(head) }
        append(words.removePrefix(head))
      },
      color = hand.muted,
      style = type.bodySmall,
      maxLines = 1,
      overflow = TextOverflow.Ellipsis
    )
  }
}

@Composable
private fun ChatRowView(
  row: ChatRow,
  fleet: String,
  zone: TimeZone,
  open: Set<String>,
  onToggle: (String) -> Unit,
  onTarget: (ThreadTarget) -> Unit
) {
  when (row) {
    is ChatRow.Day -> DayLine(row.label)
    is ChatRow.Hand -> HandLine(row.entry.entry, zone)
    is ChatRow.Wakes ->
      WakesLine(row.entry, zone, row.key in open) { onToggle(row.key) }
    is ChatRow.Message ->
      if (row.mine) OperatorBubble(row.entry, fleet, zone, onTarget)
      else SupervisorBubble(row.entry, fleet, zone, onTarget)
  }
}

@Composable
private fun LatestButton(count: Int, onLatest: () -> Unit) {
  val hand = LocalHand.current
  val coarse =
    LocalConfiguration.current.touchscreen != Configuration.TOUCHSCREEN_NOTOUCH
  val control = if (coarse) 44.dp else 32.dp
  var spoken by remember { mutableStateOf(count) }
  LaunchedEffect(count) {
    if (spoken == count) return@LaunchedEffect
    delay(1_000)
    spoken = count
  }
  val label =
    if (spoken > 0) {
      "Scroll to latest, $spoken new message${if (spoken == 1) "" else "s"}"
    } else {
      "Scroll to latest message"
    }
  val button: @Composable () -> Unit = {
    Box(
      Modifier.size(control)
        .clip(CircleShape)
        .background(hand.bg)
        .border(1.dp, hand.lineStrong, CircleShape)
        .clickable(onClick = onLatest)
        .semantics {
          contentDescription = label
          liveRegion = LiveRegionMode.Polite
        },
      contentAlignment = Alignment.Center
    ) {
      Icon(HandIcons.Down, null, Modifier.size(20.dp), hand.fg)
    }
  }
  if (count > 0) {
    BadgedBox(
      badge = {
        Badge(containerColor = hand.primary, contentColor = hand.onPrimary) {
          Text(
            if (count > 99) "99+" else "$count",
            Modifier.clearAndSetSemantics {}
          )
        }
      }
    ) {
      button()
    }
  } else {
    button()
  }
}

@Composable
private fun OlderLoading() {
  Row(
    Modifier.fillMaxWidth().padding(vertical = 12.dp),
    horizontalArrangement = Arrangement.Center
  ) {
    Meta("Loading older messages…")
  }
}

@Composable
private fun OlderRetry(onRetry: () -> Unit) {
  Row(
    Modifier.fillMaxWidth().padding(vertical = 12.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterHorizontally)
  ) {
    Meta("Older messages could not be read.")
    Action("Retry", onRetry)
  }
}

@Composable
private fun ChatEmpty(note: String) {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.Center,
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    if (note.isNotEmpty()) Text(note, color = LocalHand.current.muted, style = type.bodyMedium)
  }
}

@Composable
private fun ChatRefused(message: String) {
  Column(
    Modifier.fillMaxSize().padding(32.dp).semantics { liveRegion = LiveRegionMode.Polite },
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text(message, Modifier.semantics { heading() }, style = type.titleMedium)
    Meta("The Board refused the conversation.")
  }
}

@Composable
private fun ChatFailed(onRetry: () -> Unit) {
  Column(
    Modifier.fillMaxSize().padding(32.dp).semantics { liveRegion = LiveRegionMode.Polite },
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text(
      "Couldn't read the conversation.",
      Modifier.semantics { heading() },
      style = type.titleMedium
    )
    Meta("The Board's answer was not read.")
    Action("Retry", onRetry)
  }
}

@Composable
private fun ChatUnpaired() {
  Column(
    Modifier.fillMaxSize().padding(32.dp).semantics { liveRegion = LiveRegionMode.Polite },
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text(
      "No longer paired",
      Modifier.semantics { heading() },
      color = LocalHand.current.ink(Tone.Fail),
      style = type.titleMedium
    )
    Meta("Pair this Companion again in the Hand window on the host.")
  }
}

@Composable
internal fun ChatContent(
  fleet: String,
  state: ChatState,
  zone: TimeZone,
  open: Set<String>,
  onToggle: (String) -> Unit,
  onOlder: () -> Unit,
  onRetryOlder: () -> Unit,
  onScrolled: (Boolean) -> Unit,
  onTarget: (ThreadTarget) -> Unit,
  list: LazyListState = rememberLazyListState()
) {
  val hand = LocalHand.current
  val rows = remember(state.page, state.older, zone) {
    chatRows(displayEntries(state.page, state.older), zone)
  }
  if (rows.isEmpty() && state.working == null) {
    ChatEmpty(state.note)
    return
  }
  val scope = rememberCoroutineScope()
  val reduce = reducedMotion()
  val threshold = with(LocalDensity.current) { 48.dp.roundToPx() }
  val rise = with(LocalDensity.current) { 8.dp.roundToPx() }
  val report = rememberUpdatedState(onScrolled)
  val older = rememberUpdatedState(onOlder)
  val head = state.page.firstOrNull()?.key
  val footer =
    state.olderLoading || state.olderFailed || (state.note.isNotEmpty() && rows.isNotEmpty())
  LaunchedEffect(list, threshold) {
    snapshotFlow {
      aboveBottom(list.firstVisibleItemIndex, list.firstVisibleItemScrollOffset, threshold)
    }
      .distinctUntilChanged()
      .collect { report.value(it) }
  }
  val shown = rememberUpdatedState(rows)
  LaunchedEffect(list, state.focus, state.jump) {
    if (state.jump?.done == true) return@LaunchedEffect
    val index = shown.value.indexOfFirst { it.key == state.focus }
    if (index >= 0) {
      list.scrollToItem(index)
      state.jump?.done = true
    }
  }
  LaunchedEffect(list, head, threshold) {
    if (head != null &&
      pinned(list.firstVisibleItemIndex, list.firstVisibleItemScrollOffset, threshold)
    ) {
      list.scrollToItem(0)
    }
  }
  LaunchedEffect(list, state.before, state.olderLoading, state.olderFailed) {
    if (state.before <= 0 || state.olderLoading || state.olderFailed) return@LaunchedEffect
    snapshotFlow {
      val info = list.layoutInfo
      val last = info.visibleItemsInfo.lastOrNull()?.index ?: -1
      last >= info.totalItemsCount - 2
    }
      .distinctUntilChanged()
      .collect { if (it) older.value() }
  }
  Box(Modifier.fillMaxSize()) {
    LazyColumn(
      Modifier.fillMaxSize(),
      state = list,
      reverseLayout = true,
      contentPadding = PaddingValues(16.dp, 12.dp),
      verticalArrangement = Arrangement.spacedBy(0.dp, Alignment.Bottom)
    ) {
      state.working?.let { working ->
        item(key = "working") {
          Box(Modifier.padding(top = 14.dp)) {
            WorkingLine(working, state.live, state.now, zone)
          }
        }
      }
      itemsIndexed(rows, key = { _, row -> row.key }) { index, row ->
        val above = rows.getOrNull(index + 1)
        val gap =
          when {
            above != null -> if (row.isHandLine() && above.isHandLine()) 6.dp else 14.dp
            footer -> 14.dp
            else -> 0.dp
          }
        val focused = row.key == state.focus
        Box(
          Modifier.padding(top = gap)
            .then(
              if (focused) {
                Modifier.clip(MaterialTheme.shapes.medium)
                  .background(hand.fill(Tone.Accent))
                  .border(2.dp, hand.ink(Tone.Accent), MaterialTheme.shapes.medium)
              } else {
                Modifier
              }
            )
        ) {
          ChatRowView(row, fleet, zone, open, onToggle, onTarget)
        }
      }
      if (state.olderLoading) {
        item(key = "older-loading") {
          Box(Modifier.padding(top = 14.dp)) { OlderLoading() }
        }
      } else if (state.olderFailed) {
        item(key = "older-failed") {
          Box(Modifier.padding(top = 14.dp)) { OlderRetry(onRetryOlder) }
        }
      }
      if (state.note.isNotEmpty() && rows.isNotEmpty()) {
        item(key = "chat-note") { Meta(state.note) }
      }
    }
    Box(
      Modifier.align(Alignment.TopCenter)
        .fillMaxWidth()
        .height(16.dp)
        .background(Brush.verticalGradient(listOf(hand.bg, Color.Transparent)))
    )
    AnimatedVisibility(
      visible = state.aboveBottom,
      modifier = Modifier.align(Alignment.BottomEnd).padding(end = 16.dp, bottom = 12.dp),
      enter =
        if (reduce) EnterTransition.None
        else fadeIn(tween(150)) + slideInVertically(tween(150)) { rise },
      exit =
        if (reduce) ExitTransition.None
        else fadeOut(tween(150)) + slideOutVertically(tween(150)) { rise }
    ) {
      LatestButton(state.newReplies) {
        scope.launch {
          if (reduce) list.scrollToItem(0) else list.animateScrollToItem(0)
        }
      }
    }
  }
}

private fun ChatRow.isHandLine() = this is ChatRow.Hand || this is ChatRow.Wakes

@Composable
private fun HeadChip(
  control: HeadControl,
  primary: Boolean,
  armed: Boolean,
  enabled: Boolean,
  onClick: (HeadControl) -> Unit
) {
  val hand = LocalHand.current
  val coarse = LocalConfiguration.current.touchscreen != Configuration.TOUCHSCREEN_NOTOUCH
  val height = if (coarse) 44.dp else 32.dp
  val shape = MaterialTheme.shapes.medium
  val fill =
    when {
      control == HeadControl.Stop && armed -> hand.fill(Tone.Fail)
      primary -> hand.primary
      else -> Color.Transparent
    }
  val ink =
    when {
      control == HeadControl.Interrupt -> hand.ink(Tone.Fail)
      control == HeadControl.Stop && armed -> hand.ink(Tone.Fail)
      primary -> hand.onPrimary
      control == HeadControl.Stop -> hand.muted
      else -> hand.fg
    }
  val edge =
    when {
      control == HeadControl.Interrupt || (control == HeadControl.Stop && armed) -> hand.ink(Tone.Fail)
      primary -> Color.Transparent
      else -> hand.lineStrong
    }
  val label =
    if (control == HeadControl.Stop && armed) "Press again to stop" else control.label
  val modifier = Modifier.heightIn(min = height)
  val colors =
    ButtonDefaults.buttonColors(
      containerColor = if (fill == Color.Transparent) hand.bg else fill,
      contentColor = ink,
      disabledContainerColor =
        (if (fill == Color.Transparent) hand.bg else fill).copy(alpha = 0.55f),
      disabledContentColor = ink.copy(alpha = 0.55f)
    )
  val content: @Composable () -> Unit = {
    if (control == HeadControl.Interrupt) {
      Icon(HandIcons.Stop, null, Modifier.size(12.dp), ink)
      Spacer(Modifier.size(6.dp))
    }
    Text(label, style = type.labelLarge)
  }
  if (primary) {
    Button(
      { onClick(control) },
      modifier,
      enabled = enabled,
      shape = shape,
      colors = colors,
      contentPadding = PaddingValues(horizontal = 16.dp)
    ) { content() }
  } else {
    OutlinedButton(
      { onClick(control) },
      modifier,
      enabled = enabled,
      shape = shape,
      border = BorderStroke(1.dp, if (enabled) edge else edge.copy(alpha = 0.55f)),
      colors = colors,
      contentPadding = PaddingValues(horizontal = 14.dp)
    ) { content() }
  }
}

@Composable
private fun ChatHeadBar(
  head: ChatHead,
  searchable: Boolean,
  onSearch: () -> Unit,
  onControl: (HeadControl) -> Unit,
  models: ModelsUi? = null
) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
    Row(
      Modifier.fillMaxWidth(),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      Text(
        head.title,
        Modifier.weight(1f),
        maxLines = 1,
        overflow = TextOverflow.Ellipsis,
        style = type.labelLarge
      )
      if (models?.state?.visible == true) ModelMenu(models)
      if (searchable) {
        IconButton(onSearch) { Icon(HandIcons.Search, "Search the conversation", Modifier.size(20.dp)) }
      }
      head.controls.forEach { control ->
        HeadChip(
          control,
          primary =
            (control == HeadControl.Resume) ||
              (control == HeadControl.Start && HeadControl.Resume !in head.controls),
          armed = control == HeadControl.Stop && head.stopArmed,
          enabled = head.enabled,
          onClick = onControl
        )
      }
    }
    head.reason?.let { Meta(it) }
    head.hold?.let { Text(heldLine(it), color = hand.ink(Tone.Fail), style = type.bodySmall) }
    head.note?.let { note ->
      if (note.text.isNotEmpty()) {
        Text(
          note.text,
          color = if (note.tone == Tone.Neutral) hand.fg else hand.ink(note.tone),
          style = type.bodySmall
        )
      }
      note.warn?.takeIf(String::isNotEmpty)?.let {
        Text(it, color = hand.ink(Tone.Wait), style = type.bodySmall)
      }
    }
  }
}

@Composable
private fun rememberDraftField(initial: String): MutableState<TextFieldValue> =
  rememberSaveable(stateSaver = TextFieldValue.Saver) {
    mutableStateOf(TextFieldValue(initial))
  }

@Composable
internal fun ChatComposer(
  hint: String,
  blocked: Boolean,
  sending: Boolean,
  error: String,
  sendNote: String,
  note: String,
  draft: String,
  selection: TextRange,
  attached: List<Attached>,
  uploading: List<String>,
  attachError: String,
  input: MutableState<TextFieldValue>,
  onEdit: (TextFieldValue) -> Unit,
  onSend: () -> Unit,
  onHint: () -> Unit,
  onAttach: AttachActions,
  onDetach: (Int) -> Unit,
  primary: Boolean = true
) {
  val hand = LocalHand.current
  val configuration = LocalConfiguration.current
  val coarse = configuration.touchscreen != Configuration.TOUCHSCREEN_NOTOUCH
  val accent = hand.ink(Tone.Accent)
  val interactions = remember { MutableInteractionSource() }
  val focused by interactions.collectIsFocusedAsState()
  val shape = HandShapes.large
  val density = LocalDensity.current
  val imeDp = with(density) { WindowInsets.ime.getBottom(density).toDp().value.toInt() }
  val maxText = composerMaxDp(configuration.screenHeightDp, imeDp).dp
  val canSend =
    (input.value.text.isNotBlank() || attached.isNotEmpty()) && !sending && uploading.isEmpty()
  LaunchedEffect(draft) {
    input.value = composerValue(input.value, draft, selection)
  }
  Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
    Box {
      Column(
        Modifier.fillMaxWidth()
          .background(hand.bg, shape)
          .border(1.dp, if (focused) accent else hand.lineStrong, shape)
          .padding(4.dp, 4.dp, 4.dp, 8.dp)
      ) {
        if (attached.isNotEmpty() || uploading.isNotEmpty()) {
          AttachChips(attached, uploading, !sending, onDetach)
        }
        BasicTextField(
          value = input.value,
          onValueChange = onEdit,
          modifier =
            Modifier.fillMaxWidth()
              .padding(horizontal = 10.dp, vertical = 8.dp)
              .heightIn(min = 44.dp, max = maxText),
          textStyle = type.bodyMedium.copy(color = hand.fg),
          cursorBrush = SolidColor(accent),
          interactionSource = interactions,
          decorationBox = { field ->
            if (input.value.text.isEmpty()) {
              Box {
                Text("Message the supervisor", color = hand.muted, style = type.bodyMedium)
                field()
              }
            } else {
              field()
            }
          }
        )
        Row(
          Modifier.fillMaxWidth().padding(start = 10.dp, end = 6.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.spacedBy(12.dp)
        ) {
          AttachMenu("Attach", onAttach, !sending && attached.size + uploading.size < MAX_ATTACHED, coarse)
          when {
            error.isNotEmpty() ->
              Text(error, Modifier.weight(1f), color = hand.ink(Tone.Fail), style = type.bodySmall)
            attachError.isNotEmpty() ->
              Text(
                attachError,
                Modifier.weight(1f),
                color = hand.ink(Tone.Fail),
                style = type.bodySmall
              )
            sendNote.isNotEmpty() ->
              Text(sendNote, Modifier.weight(1f), color = hand.muted, style = type.bodySmall)
            hint.isNotEmpty() ->
              Text(
                hint,
                Modifier.weight(1f)
                  .then(if (blocked) Modifier.clickable(onClick = onHint) else Modifier),
                color = if (blocked) accent else hand.muted,
                style = type.bodySmall
              )
            else -> Spacer(Modifier.weight(1f))
          }
          val sendShape = HandShapes.medium
          val sendModifier = Modifier.heightIn(min = if (coarse) 44.dp else 32.dp)
          val send: @Composable () -> Unit = {
            Text(if (error.isEmpty()) "Send" else "Retry", style = type.labelLarge)
          }
          if (primary) {
            Button(
              onSend,
              enabled = canSend,
              modifier = sendModifier,
              shape = sendShape,
              colors =
                ButtonDefaults.buttonColors(
                  containerColor = hand.primary,
                  contentColor = hand.onPrimary,
                  disabledContainerColor = hand.primary.copy(alpha = 0.55f),
                  disabledContentColor = hand.onPrimary.copy(alpha = 0.55f)
                ),
              contentPadding = PaddingValues(horizontal = 20.dp)
            ) { send() }
          } else {
            OutlinedButton(
              onSend,
              enabled = canSend,
              modifier = sendModifier,
              shape = sendShape,
              border = BorderStroke(1.dp, hand.lineStrong),
              colors =
                ButtonDefaults.outlinedButtonColors(
                  contentColor = hand.fg,
                  disabledContentColor = hand.fg.copy(alpha = 0.55f)
                ),
              contentPadding = PaddingValues(horizontal = 20.dp)
            ) { send() }
          }
        }
      }
      if (note.isNotEmpty()) {
        Text(
          note,
          Modifier.align(Alignment.TopEnd)
            .offset(y = (-9).dp)
            .background(hand.bg)
            .padding(horizontal = 6.dp),
          color = hand.muted,
          style = type.bodySmall
        )
      }
    }
  }
}

@Composable
fun ChatScreen(
  fleet: String,
  state: ChatState,
  onOlder: () -> Unit,
  onRetry: () -> Unit,
  onRetryOlder: () -> Unit,
  onScrolled: (Boolean) -> Unit,
  onTarget: (ThreadTarget) -> Unit,
  zone: TimeZone = TimeZone.getDefault(),
  expand: Set<String> = emptySet(),
  hint: String = "",
  hintBlocked: Boolean = false,
  onHint: () -> Unit = {},
  onEdit: (String, TextRange) -> Unit = { _, _ -> },
  onSend: () -> Unit = {},
  onAttach: AttachActions = AttachActions({}),
  onDetach: (Int) -> Unit = {},
  head: ChatHead,
  onControl: (HeadControl) -> Unit = {},
  onSearch: () -> Unit = {},
  onRetryReveal: () -> Unit = {},
  models: ModelsUi? = null,
  input: MutableState<TextFieldValue> = rememberDraftField(state.draft)
) {
  var openText by rememberSaveable { mutableStateOf(expand.joinToString("\u0000")) }
  val open = remember(openText) {
    openText.split('\u0000').filter(String::isNotEmpty).toSet()
  }
  val toggle: (String) -> Unit = { key ->
    val next = if (key in open) open - key else open + key
    openText = next.joinToString("\u0000")
  }
  Box(Modifier.fillMaxSize()) {
    when {
      state.unpaired -> ChatUnpaired()
      chatBody(state) == ChatBody.Refused -> ChatRefused(state.refused.orEmpty())
      chatBody(state) == ChatBody.Failed -> ChatFailed(onRetry)
      chatBody(state) == ChatBody.Loading -> Loading()
      else ->
        Column(Modifier.fillMaxSize()) {
          ChatHeadBar(head, state.history, onSearch, onControl, models)
          HorizontalDivider(color = LocalHand.current.line)
          if (state.revealMissing) {
            Text(
              REVEAL_MISSING,
              Modifier.fillMaxWidth().padding(16.dp, 8.dp).semantics { liveRegion = LiveRegionMode.Polite },
              color = LocalHand.current.ink(Tone.Wait),
              style = type.bodySmall
            )
          }
          if (state.revealFailed) {
            Row(
              Modifier.fillMaxWidth().padding(16.dp, 4.dp).semantics { liveRegion = LiveRegionMode.Polite },
              verticalAlignment = Alignment.CenterVertically,
              horizontalArrangement = Arrangement.spacedBy(12.dp)
            ) {
              Text(
                REVEAL_FAILED,
                Modifier.weight(1f),
                color = LocalHand.current.ink(Tone.Wait),
                style = type.bodySmall
              )
              Action("Retry", onRetryReveal)
            }
          }
          Box(Modifier.weight(1f)) {
            ChatContent(
              fleet,
              state,
              zone,
              open,
              toggle,
              onOlder,
              onRetryOlder,
              onScrolled,
              onTarget
            )
          }
          ChatComposer(
            hint = hint,
            blocked = hintBlocked,
            sending = state.sending,
            error = state.sendError,
            sendNote = state.sendNote,
            note = state.draftNote,
            draft = state.draft,
            selection = state.selection,
            attached = state.attached,
            uploading = state.uploading,
            attachError = state.attachError,
            input = input,
            onEdit = { value ->
              input.value = value
              onEdit(value.text, value.selection)
            },
            onSend = onSend,
            onHint = onHint,
            onAttach = onAttach,
            onDetach = onDetach,
            primary = head.sendPrimary
          )
        }
    }
  }
}
