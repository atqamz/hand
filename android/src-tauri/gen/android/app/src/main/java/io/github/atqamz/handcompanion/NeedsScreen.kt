package io.github.atqamz.handcompanion

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.node.Ref
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.isTraversalGroup
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp

internal val KEY_ROW = 48.dp

private val FIXED_KEYS = listOf(listOf("1", "2", "3"), listOf("esc", "up", "down"), listOf("enter"))

private fun title(need: Need): String {
  val word = need.word.lowercase().replaceFirstChar(Char::uppercase)
  val title = need.title ?: return "$word ${need.ref.orEmpty()}".trim()
  return if (title.startsWith("$word ", ignoreCase = true)) title else "$word · $title"
}

internal fun supervisorLabel(supervisor: Supervisor?) =
  supervisor?.let { s ->
    listOfNotNull(accountLabel(s.harness, s.account), s.model, s.effort).joinToString(" ").takeIf(String::isNotEmpty)
  }

internal fun meta(entry: Entry, supervisor: Supervisor?, sent: String?): String {
  if (sent != null) return sent
  val need = entry.need
  return when (need.kind) {
    "blocked" -> listOfNotNull(need.ref, supervisorLabel(supervisor)).joinToString(" · ")
    else ->
      listOfNotNull(
          need.ref,
          need.task,
          need.attemptMeta?.let { accountLabel(it.harness, it.account) },
          need.createdAt?.let(::localTime)
        )
        .joinToString(" · ")
  }
}

@Composable
private fun NeedRow(entry: Entry, supervisor: Supervisor?, sent: String?, onClick: (() -> Unit)?) {
  val hand = LocalHand.current
  val tone = toneOf(entry.need.tone)
  Row(
    Modifier.fillMaxWidth()
      .heightIn(min = 52.dp)
      .clickable(enabled = onClick != null) { onClick?.invoke() }
      .semantics { if (entry.opens == Opens.Card || entry.opens == Opens.Choice) stateDescription = "Collapsed" }
      .padding(16.dp, 8.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(glyph(tone), null, Modifier.size(20.dp), hand.ink(tone))
    Column(Modifier.weight(1f)) {
      Text(title(entry.need), maxLines = 2, overflow = TextOverflow.Ellipsis, style = type.bodyLarge)
      Meta(meta(entry, supervisor, sent))
    }
    if (onClick != null) {
      Icon(
        HandIcons.Chevron,
        null,
        Modifier.size(16.dp).rotate(if (entry.opens == Opens.Unshown || entry.opens == Opens.Report) -90f else 0f),
        hand.muted
      )
    }
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun NeedCard(
  entry: Entry,
  supervisor: Supervisor?,
  sent: String?,
  countdown: String?,
  onClose: () -> Unit,
  content: @Composable ColumnScope.() -> Unit
) {
  val hand = LocalHand.current
  val need = entry.need
  val tone = toneOf(need.tone)
  val shape = MaterialTheme.shapes.large
  Column(Modifier.fillMaxWidth().padding(16.dp, 8.dp).clip(shape).border(1.dp, hand.line, shape)) {
    Row(
      Modifier.fillMaxWidth()
        .background(hand.fill(tone))
        .heightIn(min = KEY_ROW)
        .clickable(onClick = onClose)
        .semantics {
          heading()
          stateDescription = "Expanded"
        }
        .padding(16.dp, 12.dp),
      horizontalArrangement = Arrangement.spacedBy(12.dp)
    ) {
      Icon(glyph(tone), null, Modifier.size(20.dp), hand.ink(tone))
      Column(Modifier.weight(1f)) {
        Text(title(need), style = type.titleMedium)
        val about = meta(entry, supervisor, sent)
        Text(
          buildAnnotatedString {
            append(about)
            countdown?.let {
              if (about.isNotEmpty()) append(" · ")
              withStyle(SpanStyle(color = hand.ink(Tone.Fail), fontWeight = FontWeight.SemiBold)) {
                append("denies itself in $it")
              }
            }
          },
          color = hand.muted,
          style = type.bodySmall.copy(fontFeatureSettings = "tnum")
        )
      }
    }
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp), content = content)
  }
}

@Composable
private fun <T> DrawnAction(label: String, drawn: T, onClick: (T) -> Unit, modifier: Modifier, enabled: Boolean = true) {
  val latest by rememberUpdatedState(drawn)
  val touched = remember { Ref<T>() }
  Action(
    label,
    {
      val pressed = touched.value ?: latest
      touched.value = null
      onClick(pressed)
    },
    modifier.pointerInput(Unit) {
      awaitEachGesture {
        awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
        touched.value = latest
      }
    },
    enabled
  )
}

@Composable
private fun Key(
  label: String,
  drawn: Drawn,
  keys: List<String>,
  enabled: Boolean,
  onPress: (Drawn, List<String>) -> Unit,
  modifier: Modifier
) = DrawnAction(label, drawn to keys, { onPress(it.first, it.second) }, modifier.heightIn(min = KEY_ROW), enabled)

@Composable
private fun FixedKeys(drawn: Drawn, enabled: Boolean, onPress: (Drawn, List<String>) -> Unit) {
  Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
    FIXED_KEYS.forEach { line ->
      Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        line.forEach { Key(it, drawn, listOf(it), enabled, onPress, Modifier.weight(1f)) }
      }
    }
  }
}

@Composable
private fun OptionKeys(drawn: Drawn, options: List<AskOption>, enabled: Boolean, onPress: (Drawn, List<String>) -> Unit) {
  Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
    options.forEach { Key(it.label, drawn, it.keys, enabled, onPress, Modifier.fillMaxWidth()) }
  }
}

@Composable
private fun Misread(ref: String, drawn: Drawn, onForce: (Drawn) -> Unit) {
  val hand = LocalHand.current
  var open by remember(ref) { mutableStateOf(false) }
  Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
    Row(
      Modifier.fillMaxWidth()
        .heightIn(min = KEY_ROW)
        .clickable { open = !open }
        .semantics {
          role = Role.Button
          stateDescription = if (open) "Expanded" else "Collapsed"
        }
        .padding(vertical = 4.dp),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(4.dp)
    ) {
      Icon(
        HandIcons.Chevron,
        null,
        Modifier.size(16.dp).rotate(if (open) 0f else -90f),
        hand.muted
      )
      Text("Screen misread?", color = hand.muted, style = type.bodyMedium)
    }
    if (open) {
      Meta("Types the queued messages, or else the wakes, into its prompt.")
      DrawnAction("Type queued messages anyway", drawn, onForce, Modifier.heightIn(min = KEY_ROW))
    }
  }
}

@Composable
private fun ScreenExcerpt(excerpt: String?) {
  val hand = LocalHand.current
  excerpt?.let {
    Box(
      Modifier.fillMaxWidth()
        .clip(MaterialTheme.shapes.medium)
        .background(hand.screen)
        .padding(12.dp)
    ) {
      Text(it, color = hand.screenFg, style = HandMono)
    }
  }
}

@Composable
private fun BlockedBody(
  need: Need,
  supervisor: Supervisor?,
  drawn: Drawn,
  pressing: Boolean,
  onPress: (Drawn, List<String>) -> Unit,
  onForce: (Drawn) -> Unit
) {
  ScreenExcerpt(need.excerpt)
  val ask = supervisor?.ask
  val enabled = supervisor?.keys != null && !pressing
  if (ask != null) OptionKeys(drawn, ask.options, enabled, onPress) else FixedKeys(drawn, enabled, onPress)
  Misread(need.ref.orEmpty(), drawn, onForce)
}

@Composable
private fun WorkerBody(
  need: Need,
  drawn: Drawn,
  pressing: Boolean,
  onPress: (Drawn, List<String>) -> Unit,
  onOpen: () -> Unit
) {
  ScreenExcerpt(need.excerpt)
  OptionKeys(drawn, need.keys?.options.orEmpty(), !pressing, onPress)
  Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
    TextButton(onOpen, Modifier.heightIn(min = KEY_ROW)) {
      Text("Open ${need.attempt ?: need.ref.orEmpty()}", color = LocalHand.current.ink(Tone.Accent), style = type.bodyMedium)
    }
  }
}

@Composable
private fun SupervisorBody(
  need: Need,
  state: FleetState,
  drawn: Drawn,
  onControl: (Drawn, HeadControl) -> Unit,
  onChat: (Drawn) -> Unit,
  oldFiles: (@Composable () -> Unit)?
) {
  val hand = LocalHand.current
  val supervisor = state.supervisor
  val idle = state.controlBusy == null
  val row = Modifier.fillMaxWidth().heightIn(min = KEY_ROW)
  when (need.kind) {
    "stalled" -> {
      DrawnAction("Message the supervisor", drawn, onChat, row)
      if (supervisor?.status == "running") {
        DrawnAction(HeadControl.Interrupt.label, drawn, { onControl(it, HeadControl.Interrupt) }, row, idle)
      }
    }
    "limited" -> {
      Text("The supervisor hit its usage limit.", style = type.bodyMedium)
      supervisor?.let { Text(supervisorLabel(it).orEmpty(), color = hand.muted, style = HandMono) }
      DrawnAction("Switch model", drawn, onChat, row)
    }
    "artifacts" ->
      if (oldFiles != null) {
        oldFiles()
      } else {
        Text("List what is old, then delete it:", style = type.bodyMedium)
        Text("hand gc --older-than 30d", style = HandMono)
      }
    else -> {
      val controls = headControls(supervisor, "").filter { it == HeadControl.Resume || it == HeadControl.Start }
      if (controls.isEmpty()) Meta("A supervisor is already running.")
      controls.forEach { DrawnAction(it.label, drawn to it, { (at, control) -> onControl(at, control) }, row, idle) }
    }
  }
  state.headNote?.let { Meta(it.text) }
}

@Composable
private fun TriageHead(triage: Triage, onStep: (Int) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .heightIn(min = KEY_ROW)
      .padding(start = 16.dp, end = 8.dp)
      .semantics { isTraversalGroup = true },
    verticalAlignment = Alignment.CenterVertically
  ) {
    Text(
      "${triage.at} of ${triage.of}",
      Modifier.weight(1f).semantics { liveRegion = LiveRegionMode.Polite },
      color = hand.fg,
      style = type.labelLarge
    )
    if (triage.of > 1) {
      Step(
        if (triage.first) "No previous ticket, this is ticket ${triage.at} of ${triage.of}"
        else "Previous ticket, ${triage.at - 1} of ${triage.of}",
        180f,
        !triage.first
      ) { onStep(-1) }
      Step(
        if (triage.last) "No next ticket, this is ticket ${triage.at} of ${triage.of}"
        else "Next ticket, ${triage.at + 1} of ${triage.of}",
        0f,
        !triage.last
      ) { onStep(1) }
    }
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun Step(name: String, turn: Float, enabled: Boolean, onClick: () -> Unit) {
  IconButton(onClick, Modifier.size(KEY_ROW).semantics { contentDescription = name }, enabled) {
    Icon(HandIcons.Chevron, null, Modifier.size(20.dp).rotate(turn))
  }
}

@Composable
private fun AllClear(state: FleetState) {
  val hand = LocalHand.current
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Icon(HandIcons.Passing, null, Modifier.size(40.dp), hand.ink(Tone.Pass))
    Text("All clear", style = type.headlineSmall)
    Meta(
      listOfNotNull(state.cleared?.let { "since $it" }, state.summary).joinToString(" · "),
    )
    state.limits.forEach { LimitLine(it) }
  }
}

@Composable
private fun LimitLine(text: String) {
  Text(
    text,
    Modifier.fillMaxWidth().padding(16.dp, 8.dp),
    color = LocalHand.current.ink(Tone.Wait),
    style = type.bodySmall
  )
}

@Composable
fun NeedsScreen(
  state: FleetState,
  onToggle: (String) -> Unit,
  onReport: (String) -> Unit,
  onNotice: (String) -> Unit,
  onPress: (Drawn, List<String>) -> Unit,
  onForce: (Drawn) -> Unit,
  onAttempt: (String) -> Unit,
  choice: @Composable (String) -> Unit,
  onStep: (Int) -> Unit = {},
  onControl: (HeadControl) -> Unit = {},
  onChat: () -> Unit = {},
  oldFiles: (@Composable () -> Unit)? = null,
  act: (() -> Unit) -> Unit = { it() },
  onSupervisor: (Drawn, () -> Unit) -> Unit = { _, action -> action() }
) {
  if (state.entries.isEmpty()) return AllClear(state)
  val open = state.openKey()
  val entries = state.entries
  val list = rememberLazyListState()
  LaunchedEffect(open) { if (open != null) list.scrollToItem(0) }
  Column(Modifier.fillMaxSize()) {
    state.triage()?.let { TriageHead(it, onStep) }
    LazyColumn(Modifier.weight(1f), list) {
      entries.firstOrNull { it.key == open }?.let { entry ->
        val ref = entry.need.ref.orEmpty()
        val attempt = entry.need.attempt?.takeIf(String::isNotEmpty)
        val drawn = state.drawn(entry)
        item(key = "card:${entry.key}") {
          NeedCard(
            entry,
            state.supervisor,
            state.pressed[entry.key],
            if (entry.need.kind in SCREEN_KINDS) state.left else null,
            { onToggle(entry.key) }
          ) {
            when {
              entry.need.kind == "blocked" ->
                BlockedBody(
                  entry.need,
                  state.supervisor,
                  drawn,
                  entry.key in state.pressing,
                  onPress,
                  { at -> act { onForce(at) } }
                )
              entry.need.kind == "worker" ->
                WorkerBody(entry.need, drawn, entry.key in state.pressing, onPress) {
                  onAttempt(attempt ?: ref)
                }
              entry.opens == Opens.Choice -> choice(ref)
              else ->
                SupervisorBody(
                  entry.need,
                  state,
                  drawn,
                  { at, control -> act { onSupervisor(at) { onControl(control) } } },
                  { at -> act { onSupervisor(at, onChat) } },
                  oldFiles
                )
            }
          }
        }
      }
      items(state.limits) { LimitLine(it) }
      items(entries.filter { it.key != open }, key = { it.key }) { entry ->
        val ref = entry.need.ref.orEmpty()
        val attempt = entry.need.attempt?.takeIf(String::isNotEmpty)
        val sent = state.pressed[entry.key]
        when (entry.opens) {
          Opens.Card, Opens.Choice -> NeedRow(entry, state.supervisor, sent) { onToggle(entry.key) }
          Opens.Report -> NeedRow(entry, state.supervisor, sent) { onReport(ref) }
          Opens.Unshown ->
            NeedRow(entry, state.supervisor, sent) {
              if (attempt != null) onAttempt(attempt) else onNotice(notShown(entry.unshown()))
            }
          Opens.Row -> NeedRow(entry, state.supervisor, sent, attempt?.let { { onAttempt(it) } })
        }
      }
      if (state.more > 0) {
        item { Box(Modifier.padding(16.dp)) { Meta("${state.more} more waiting") } }
      }
    }
  }
}
