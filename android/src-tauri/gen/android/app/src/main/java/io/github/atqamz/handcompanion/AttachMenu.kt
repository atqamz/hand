package io.github.atqamz.handcompanion

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.heightIn
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.TextButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

class AttachActions(
  val photos: () -> Unit,
  val camera: (() -> Unit)? = null,
  val files: (() -> Unit)? = null
)

class PictureAttach(val actions: AttachActions, val onDetach: (Int) -> Unit)

internal fun attachChoices(actions: AttachActions): List<Pair<String, () -> Unit>> =
  listOfNotNull(
    "Photos" to actions.photos,
    actions.camera?.let { "Camera" to it },
    actions.files?.let { "Files" to it }
  )

@Composable
internal fun AttachMenu(
  label: String,
  actions: AttachActions,
  enabled: Boolean,
  coarse: Boolean,
  modifier: Modifier = Modifier
) {
  var open by remember { mutableStateOf(false) }
  val accent = LocalHand.current.ink(Tone.Accent)
  Box(modifier) {
    TextButton(
      { open = true },
      enabled = enabled,
      modifier = Modifier.heightIn(min = if (coarse) 44.dp else 32.dp),
      colors = ButtonDefaults.textButtonColors(contentColor = accent)
    ) {
      Text(label, style = type.labelLarge)
    }
    DropdownMenu(open, { open = false }) {
      MenuItems(attachChoices(actions).map { (name, act) -> name to { open = false; act() } })
    }
  }
}
