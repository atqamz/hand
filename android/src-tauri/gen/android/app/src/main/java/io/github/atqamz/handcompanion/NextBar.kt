package io.github.atqamz.handcompanion

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal fun moreLine(count: Int) = "$count more ${if (count == 1) "needs" else "need"} you"

internal fun nextLabel(need: Need) =
  "Next: ${need.word.lowercase().replaceFirstChar(Char::uppercase)} ${needRef(need).ifEmpty { need.ref.orEmpty() }}".trim()

fun Need.names(ref: String) = this.ref == ref || decision == ref || report == ref

private fun uptime() = System.nanoTime() / 1_000_000

@Composable
fun NextBar(item: String, offer: Offer?, onNext: (Entry) -> Unit, elapsed: () -> Long = ::uptime) {
  Slot(offer) {
    val since = remember(item, offer?.entry?.key) { elapsed() }
    Column(Modifier.fillMaxWidth().padding(16.dp, 8.dp)) {
      if (offer != null) {
        Text(
          moreLine(offer.count),
          color = LocalHand.current.muted,
          maxLines = 2,
          overflow = TextOverflow.Ellipsis,
          style = type.bodySmall
        )
        Row(
          Modifier.fillMaxWidth().heightIn(min = 48.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.End
        ) {
          offer.entry?.let { entry ->
            Next(entry, Modifier.fillMaxWidth()) { if (elapsed() - since >= OPEN_PAUSE_MILLIS) onNext(entry) }
          }
        }
      }
    }
  }
}

@Composable
fun PageNextBar(
  open: Boolean,
  settled: Boolean,
  offer: Offer?,
  onAll: () -> Unit,
  onNext: (Entry) -> Unit,
  elapsed: () -> Long = ::uptime
) {
  var seen by rememberSaveable { mutableStateOf(false) }
  if (open) seen = true
  if (!seen) return
  val shown = offer?.let { if (settled) it else it.copy(entry = null) }
  Slot(shown) {
    val since = remember(shown?.entry?.key) { elapsed() }
    fun tap(action: () -> Unit) {
      if (elapsed() - since >= OPEN_PAUSE_MILLIS) action()
    }
    BoxWithConstraints(Modifier.fillMaxWidth()) {
      val stacked = LocalDensity.current.fontScale > 1f || maxWidth < 360.dp
      Column(Modifier.fillMaxWidth().padding(16.dp, 8.dp)) {
        if (stacked) {
          Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)
          ) {
            Text(
              shown?.let { moreLine(it.count) }.orEmpty(),
              Modifier.weight(1f),
              color = LocalHand.current.muted,
              maxLines = 2,
              overflow = TextOverflow.Ellipsis,
              style = type.bodySmall
            )
            shown?.entry?.let { entry ->
              OutlinedButton({ tap(onAll) }, Modifier.height(48.dp), shape = MaterialTheme.shapes.medium) {
                Text("All needs", maxLines = 1)
              }
            }
          }
          Row(Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            shown?.entry?.let { entry ->
              Next(entry, Modifier.fillMaxWidth()) { tap { onNext(entry) } }
            }
          }
        } else {
          Text(
            shown?.let { moreLine(it.count) }.orEmpty(),
            color = LocalHand.current.muted,
            maxLines = 1,
            style = type.bodySmall
          )
          Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)
          ) {
            shown?.entry?.let { entry ->
              OutlinedButton({ tap(onAll) }, Modifier.height(48.dp), shape = MaterialTheme.shapes.medium) {
                Text("All needs", maxLines = 1)
              }
              Next(entry, Modifier.weight(1f)) { tap { onNext(entry) } }
            }
          }
        }
      }
    }
  }
}

@Composable
private fun Slot(offer: Offer?, content: @Composable () -> Unit) {
  val density = LocalDensity.current
  if (offer == null || keyboardShown(WindowInsets.ime.getBottom(density), WindowInsets.navigationBars.getBottom(density))) return
  HorizontalDivider(color = LocalHand.current.line)
  content()
}

@Composable
private fun Next(entry: Entry, modifier: Modifier, onClick: () -> Unit) =
  Button(
    onClick,
    modifier.heightIn(min = 48.dp),
    shape = MaterialTheme.shapes.medium,
    contentPadding = PaddingValues(horizontal = 16.dp)
  ) {
    Text(
      nextLabel(entry.need),
      Modifier.weight(1f),
      maxLines = 2,
      overflow = TextOverflow.Ellipsis,
      textAlign = TextAlign.Center
    )
    Icon(HandIcons.Chevron, null, Modifier.padding(start = 8.dp).size(16.dp).rotate(-90f))
  }
