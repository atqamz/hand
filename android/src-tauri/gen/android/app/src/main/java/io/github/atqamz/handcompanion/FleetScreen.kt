package io.github.atqamz.handcompanion

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal val TABS_HEIGHT = 80.dp

internal fun fleetMenu(onAlerts: () -> Unit, onSkills: () -> Unit) = listOf("Alerts" to onAlerts, "Skills" to onSkills)

@Composable
private fun TopBar(id: String, state: FleetState, onBack: () -> Unit, onSkills: () -> Unit, onAlerts: () -> Unit) {
  val hand = LocalHand.current
  val mark = hand.tints[tint(id)]
  Box(Modifier.fillMaxWidth().height(3.dp).background(mark))
  Row(
    Modifier.fillMaxWidth().height(56.dp).padding(end = 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    IconButton(onBack) { Icon(HandIcons.Back, "Back", Modifier.size(20.dp)) }
    Icon(HandIcons.Mark, null, Modifier.size(22.dp), mark)
    Text(
      state.name ?: id,
      Modifier.weight(1f),
      maxLines = 1,
      overflow = TextOverflow.Ellipsis,
      style = type.headlineSmall
    )
    state.pill?.let { Chip(it.text, it.tone, 24, glyph(it.tone)) }
    Menu(fleetMenu(onAlerts, onSkills))
  }
  HorizontalDivider(color = hand.line)
}

fun tabLabel(tab: Tab, state: FleetState) =
  when {
    tab == Tab.Needs && state.waiting > 0 -> "Needs, ${state.waiting} waiting"
    tab == Tab.Chat && state.working -> "Chat, supervisor working"
    else -> tab.name
  }

@Composable
private fun RowScope.TabItem(
  tab: Tab,
  state: FleetState,
  onTab: (Tab) -> Unit,
  badge: (@Composable () -> Unit)?
) {
  val icon =
    when (tab) {
      Tab.Needs -> HandIcons.Needs
      Tab.Tasks -> HandIcons.Tasks
      Tab.Chat -> HandIcons.Chat
    }
  NavigationBarItem(
    selected = (state.tab ?: Tab.Tasks) == tab,
    onClick = { onTab(tab) },
    modifier = Modifier.semantics { contentDescription = tabLabel(tab, state) },
    icon = {
      if (badge == null) Icon(icon, null, Modifier.size(24.dp))
      else BadgedBox({ badge() }) { Icon(icon, null, Modifier.size(24.dp)) }
    },
    label = { Text(tab.name) }
  )
}

@Composable
private fun Tabs(state: FleetState, onTab: (Tab) -> Unit) {
  val hand = LocalHand.current
  NavigationBar {
    TabItem(
      Tab.Needs,
      state,
      onTab,
      if (state.waiting > 0) {
        {
          Badge(containerColor = hand.fill(state.tone), contentColor = hand.ink(state.tone)) {
            Text("${state.waiting}")
          }
        }
      } else null
    )
    TabItem(Tab.Tasks, state, onTab, null)
    TabItem(
      Tab.Chat,
      state,
      onTab,
      if (state.working) {
        { Badge(containerColor = hand.ink(Tone.Accent)) }
      } else null
    )
  }
}

@Composable
private fun Warning(text: String, onClose: () -> Unit) {
  Row(
    Modifier.fillMaxWidth().background(LocalHand.current.fill(Tone.Neutral)).padding(start = 16.dp, end = 4.dp),
    verticalAlignment = Alignment.CenterVertically
  ) {
    Text(
      text,
      Modifier.weight(1f).padding(vertical = 12.dp).semantics { liveRegion = LiveRegionMode.Polite },
      style = type.bodyMedium
    )
    TextButton(onClose) { Text("Close") }
  }
}

@Composable
internal fun Loading() {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text("Loading…", style = type.titleMedium)
  }
}

@Composable
fun FleetScreen(
  id: String,
  state: FleetState,
  onBack: () -> Unit,
  onRetry: () -> Unit,
  onTab: (Tab) -> Unit,
  onToggle: (String) -> Unit,
  onReport: (String) -> Unit,
  onNotice: (String) -> Unit,
  onTask: (String) -> Unit,
  onShowAll: () -> Unit,
  onPress: (Drawn, List<String>) -> Unit,
  onForce: (Drawn) -> Unit,
  onAttempt: (String) -> Unit,
  onSkills: () -> Unit = {},
  onAlerts: () -> Unit = {},
  search: TaskSearchUi? = null,
  onStep: (Int) -> Unit = {},
  onControl: (HeadControl) -> Unit = {},
  oldFiles: (@Composable () -> Unit)? = null,
  onCloseWarning: (String) -> Unit = {},
  act: (() -> Unit) -> Unit = { it() },
  onSupervisor: (Drawn, () -> Unit) -> Unit = { _, action -> action() },
  onNext: (Entry) -> Unit = {},
  elapsed: () -> Long = { System.nanoTime() / 1_000_000 },
  chat: @Composable () -> Unit,
  choice: @Composable (String) -> Unit
) {
  Column(Modifier.fillMaxSize().safeDrawingPadding()) {
    TopBar(id, state, onBack, onSkills, onAlerts)
    state.band?.let { BandView(it, onRetry) }
    Box(Modifier.weight(1f)) {
      when (body(state)) {
        Body.Unpaired ->
          Column(Modifier.fillMaxSize().padding(32.dp), Arrangement.Center, Alignment.CenterHorizontally) {
            Text("No longer paired", color = LocalHand.current.ink(Tone.Fail), style = type.titleMedium)
            Meta("Pair this Companion again in the Hand window on the host.")
          }
        Body.Loading -> Loading()
        Body.Needs ->
          NeedsScreen(
            state,
            onToggle,
            onReport,
            onNotice,
            onPress,
            onForce,
            onAttempt,
            choice,
            onStep,
            onControl,
            { onTab(Tab.Chat) },
            oldFiles,
            act,
            onSupervisor
          )
        Body.Tasks -> TasksScreen(state, onTask, onShowAll, onRetry, search)
        Body.Chat -> chat()
      }
    }
    state.warnings.forEach { (ref, text) -> Warning("$ref: $text") { onCloseWarning(ref) } }
    state.notice?.let {
      Text(
        it.text,
        Modifier.fillMaxWidth()
          .background(LocalHand.current.fill(Tone.Neutral))
          .semantics { liveRegion = LiveRegionMode.Polite }
          .padding(16.dp, 12.dp),
        style = type.bodyMedium
      )
    }
    val density = LocalDensity.current
    val keyboard =
      keyboardShown(WindowInsets.ime.getBottom(density), WindowInsets.navigationBars.getBottom(density))
    if (body(state) == Body.Needs) {
      (state.openKey() ?: state.finished)?.let { NextBar(it, state.needsOffer(), onNext, elapsed) }
    }
    if (tabsVisible(state.tab, keyboard)) Tabs(state, onTab)
  }
}
