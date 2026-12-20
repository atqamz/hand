package io.github.atqamz.handcompanion

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.Checkbox
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

private val GC_ROW = Modifier.fillMaxWidth().heightIn(min = KEY_ROW)

@Composable
internal fun OldFilesBody(
  state: GcState,
  onToggle: (String) -> Unit,
  onAsk: () -> Unit,
  onCancel: () -> Unit,
  onDelete: () -> Unit,
  onReload: () -> Unit,
  onChat: () -> Unit
) {
  val hand = LocalHand.current
  val data = state.data
  when {
    !state.available -> {
      Text("List what is old, then delete it:", style = type.bodyMedium)
      Text("hand gc --older-than $GC_AGE", style = HandMono)
    }
    data == null && state.problem != null -> {
      Meta(state.problem, hand.ink(Tone.Fail))
      Action("List again", onReload, GC_ROW)
    }
    data == null -> Meta("Listing old files…")
    else -> {
      Text(
        "Files in reports/ and shots/ not changed for ${data.olderThan}. Nothing is deleted until you confirm.",
        style = type.bodyMedium
      )
      Text(
        "${gcCount(data.totalFiles, data.totalBytes)} in ${data.groups.size} groups",
        style = type.titleSmall
      )
      state.shown.forEach { group ->
        Row(
          GC_ROW.toggleable(
            value = group.path in state.ticked,
            enabled = !state.deleting,
            role = Role.Checkbox,
            onValueChange = { onToggle(group.path) }
          ),
          verticalAlignment = Alignment.CenterVertically
        ) {
          Checkbox(group.path in state.ticked, null, enabled = !state.deleting)
          Column(Modifier.padding(start = 8.dp)) {
            Text(group.path, style = HandMono)
            Meta("${gcCount(group.files, group.bytes)} · oldest ${group.oldest.take(10)}")
            if (group.inUse) Meta("in use: ${group.reason}", hand.ink(Tone.Wait))
          }
        }
      }
      if (state.hidden > 0) Meta("${state.hidden} smaller groups are not listed and are never deleted from here.")
      Confirm(state, onAsk, onCancel, onDelete, onReload, onChat)
    }
  }
  state.note?.let {
    Text(
      it,
      Modifier.semantics { liveRegion = LiveRegionMode.Polite },
      color = hand.ink(if (state.noteWarn) Tone.Fail else Tone.Pass),
      style = type.bodyMedium
    )
  }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Confirm(
  state: GcState,
  onAsk: () -> Unit,
  onCancel: () -> Unit,
  onDelete: () -> Unit,
  onReload: () -> Unit,
  onChat: () -> Unit
) {
  val hand = LocalHand.current
  val count = gcCount(state.pickedFiles, state.pickedBytes)
  if (state.confirming) {
    Column(
      Modifier.fillMaxWidth()
        .background(hand.fill(Tone.Wait), MaterialTheme.shapes.medium)
        .border(1.dp, hand.ink(Tone.Wait), MaterialTheme.shapes.medium)
        .padding(12.dp),
      verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      Text(
        "Delete $count from ${state.pickedGroups.size} groups older than ${state.data?.olderThan}? This cannot be undone.",
        style = type.bodyMedium
      )
      FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("Delete now", onDelete, Modifier.heightIn(min = KEY_ROW), !state.deleting)
        Action("Cancel", onCancel, Modifier.heightIn(min = KEY_ROW))
      }
    }
    return
  }
  FlowRow(
    Modifier.fillMaxWidth(),
    horizontalArrangement = Arrangement.spacedBy(8.dp),
    verticalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    val keys = Modifier.heightIn(min = KEY_ROW)
    Action(
      if (state.deleting) "Deleting…" else "Delete $count",
      onAsk,
      keys,
      state.pickedFiles > 0 && !state.deleting
    )
    Action("Ask the supervisor", onChat, keys)
    Action("List again", onReload, keys, !state.deleting && !state.loading)
  }
}
