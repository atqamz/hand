package io.github.atqamz.handcompanion

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp

fun shareSummary(files: Int, text: Boolean): String {
  val parts =
    listOfNotNull(
      if (files == 1) "1 file" else if (files > 1) "$files files" else null,
      if (text) "text" else null
    )
  return parts.joinToString(" and ")
}

@Composable
fun ShareScreen(summary: String, fleets: List<FleetRow>, onPick: (String) -> Unit, onCancel: () -> Unit) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxSize().safeDrawingPadding()) {
    Row(
      Modifier.fillMaxWidth().height(56.dp).padding(end = 16.dp),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      IconButton(onCancel) { Icon(HandIcons.Back, "Back", Modifier.size(20.dp)) }
      Text("Share to which fleet?", style = type.titleMedium)
    }
    HorizontalDivider(color = hand.line)
    Text(summary, Modifier.padding(16.dp, 12.dp), color = hand.muted, style = type.bodyMedium)
    Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
      fleets.forEach { row ->
        HorizontalDivider(color = hand.line)
        Text(
          row.name,
          Modifier.fillMaxWidth()
            .clickable(role = Role.Button) { onPick(row.id) }
            .heightIn(min = 56.dp)
            .padding(16.dp, 16.dp),
          style = type.titleMedium
        )
      }
      HorizontalDivider(color = hand.line)
    }
  }
}
