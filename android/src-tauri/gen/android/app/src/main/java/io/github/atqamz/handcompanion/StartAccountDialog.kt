package io.github.atqamz.handcompanion

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

@Composable
internal fun StartAccountDialog(
  accounts: List<String>,
  selected: String,
  onPick: (String) -> Unit,
  onStart: () -> Unit,
  onDismiss: () -> Unit
) {
  AlertDialog(
    onDismissRequest = onDismiss,
    title = { Text("Start supervisor") },
    text = {
      Column {
        Meta("Account")
        accounts.forEach { account ->
          Row(
            Modifier.fillMaxWidth()
              .clickable { onPick(account) }
              .semantics { role = Role.RadioButton }
              .padding(vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically
          ) {
            RadioButton(selected = account == selected, onClick = { onPick(account) })
            Text(account, style = type.bodyLarge)
          }
        }
      }
    },
    confirmButton = { TextButton(onStart, enabled = selected.isNotEmpty()) { Text("Start") } },
    dismissButton = { TextButton(onDismiss) { Text("Cancel") } }
  )
}
