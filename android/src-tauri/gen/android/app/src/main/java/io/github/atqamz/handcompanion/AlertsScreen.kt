package io.github.atqamz.handcompanion

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import java.util.TimeZone

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Head(head: AlertsHead) {
  val hand = LocalHand.current
  FlowRow(
    Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}.padding(16.dp, 12.dp),
    horizontalArrangement = Arrangement.SpaceBetween,
    verticalArrangement = Arrangement.spacedBy(4.dp)
  ) {
    Text(
      buildAnnotatedString {
        append(head.count)
        head.missing?.let {
          append(", ")
          withStyle(SpanStyle(color = hand.ink(Tone.Wait), fontWeight = FontWeight.SemiBold)) { append(it) }
        }
      },
      style = type.bodyMedium
    )
    head.usual?.let { Meta(it) }
  }
  HorizontalDivider(color = hand.line)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AlertRow(line: AlertLine, onOpen: (AlertOpens) -> Unit) {
  val hand = LocalHand.current
  val opens = line.opens
  val spoken =
    listOfNotNull(
        "${line.title} ${line.ref}".trim(),
        line.detail.takeIf(String::isNotEmpty),
        "${line.day} ${line.time}",
        line.mark
      )
      .joinToString(", ")
  Row(
    Modifier.fillMaxWidth()
      .then(if (opens != null) Modifier.clickable(role = Role.Button) { onOpen(opens) } else Modifier)
      .semantics(mergeDescendants = true) { contentDescription = spoken }
      .heightIn(min = 56.dp)
      .padding(16.dp, 10.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(glyph(line.tone), null, Modifier.size(20.dp), hand.ink(line.tone))
    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
      FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(line.title, Modifier.alignByBaseline(), style = type.titleSmall)
        if (line.ref.isNotEmpty()) {
          Text(line.ref, Modifier.alignByBaseline(), color = hand.ink(Tone.Accent), style = HandMono)
        }
      }
      if (line.detail.isNotEmpty()) Meta(line.detail)
    }
    Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
      Meta(line.time)
      line.mark?.let { Chip(it, Tone.Wait, 24) }
    }
    if (opens != null) RowChevron() else Spacer(Modifier.size(16.dp))
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun AlertsList(data: AlertsData, zone: TimeZone, onOpen: (AlertOpens) -> Unit) {
  val hand = LocalHand.current
  LazyColumn(Modifier.fillMaxSize()) {
    if (data.alerts.isEmpty()) {
      item { Text(ALERTS_NONE, Modifier.padding(16.dp), color = hand.muted, style = type.bodyMedium) }
    } else {
      item { Head(alertsHead(data)) }
      var day = ""
      data.alerts.forEach { alert ->
        val line = alertLine(alert, zone)
        if (line.day != day) {
          day = line.day
          item(key = "day-${line.seq}") { SectionHead(line.day) }
        }
        item(key = line.seq) { AlertRow(line, onOpen) }
      }
    }
  }
}

@Composable
private fun AlertsProblem(text: String, onRetry: () -> Unit) {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text("Couldn't read the alerts.", style = type.titleMedium)
    Meta(text)
    Action("Retry", onRetry, Modifier.height(48.dp))
  }
}

@Composable
fun AlertsScreen(
  state: AlertsState,
  onBack: () -> Unit,
  onRetry: () -> Unit,
  onOpen: (AlertOpens) -> Unit,
  zone: TimeZone = TimeZone.getDefault()
) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxSize().safeDrawingPadding()) {
    Row(
      Modifier.fillMaxWidth().height(56.dp).padding(end = 4.dp),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      IconButton(onBack) { Icon(HandIcons.Back, "Back", Modifier.size(20.dp)) }
      Text("Alerts", Modifier.weight(1f), style = type.headlineSmall)
      if (state.data != null && !state.loading) Action("Refresh", onRetry, Modifier.height(48.dp))
    }
    HorizontalDivider(color = hand.line)
    Box(Modifier.weight(1f)) {
      when {
        state.unpaired ->
          Column(Modifier.fillMaxSize().padding(32.dp), Arrangement.Center, Alignment.CenterHorizontally) {
            Text("No longer paired", color = hand.ink(Tone.Fail), style = type.titleMedium)
            Meta("Pair this Companion again in the Hand window on the host.")
          }
        state.tooOld ->
          Column(Modifier.fillMaxSize().padding(32.dp), Arrangement.Center, Alignment.CenterHorizontally) {
            Meta(ALERTS_TOO_OLD)
          }
        state.data != null ->
          Column(Modifier.fillMaxSize()) {
            if (state.problem != null) {
              Text(
                "Stale · ${state.problem}",
                Modifier.fillMaxWidth().padding(16.dp, 8.dp).semantics { liveRegion = LiveRegionMode.Polite },
                color = hand.ink(Tone.Wait),
                style = type.bodySmall
              )
            }
            AlertsList(state.data, zone, onOpen)
          }
        state.problem != null -> AlertsProblem(state.problem, onRetry)
        else -> Loading()
      }
    }
  }
}
