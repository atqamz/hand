package io.github.atqamz.handcompanion

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.DatePicker
import androidx.compose.material3.DatePickerDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberDatePickerState
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

private fun utcDay(pattern: String) =
  SimpleDateFormat(pattern, Locale.ENGLISH).apply { timeZone = TimeZone.getTimeZone("UTC") }

internal fun dayValue(millis: Long): String = utcDay("yyyy-MM-dd").format(Date(millis))

internal fun dayMillis(value: String): Long? = runCatching { utcDay("yyyy-MM-dd").parse(value)?.time }.getOrNull()

internal fun dayLabel(value: String): String =
  dayMillis(value)?.let { utcDay("d MMM yyyy").format(Date(it)) } ?: value

internal enum class TaskDay {
  Since,
  Until
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun TaskFilterSheet(ui: TaskSearchUi, onDismiss: () -> Unit, onShow: () -> Unit, onClear: () -> Unit) {
  var day by rememberSaveable { mutableStateOf<TaskDay?>(null) }
  var status by rememberSaveable { mutableStateOf(ui.state.applied?.status.orEmpty()) }
  var project by rememberSaveable { mutableStateOf(ui.state.applied?.project.orEmpty()) }
  var since by rememberSaveable { mutableStateOf(ui.state.applied?.since.orEmpty()) }
  var until by rememberSaveable { mutableStateOf(ui.state.applied?.until.orEmpty()) }
  val picks =
    TaskSearchUi(
      ui.state.copy(form = ui.state.form.copy(status = status, project = project, since = since, until = until)),
      onStatus = { status = it },
      onProject = { project = it },
      onSince = { since = it },
      onUntil = { until = it }
    )
  val send = {
    ui.onStatus(status)
    ui.onProject(project)
    ui.onSince(since)
    ui.onUntil(until)
    onShow()
  }
  ModalBottomSheet(
    onDismissRequest = onDismiss,
    sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    containerColor = LocalHand.current.bg,
    dragHandle = null
  ) {
    TaskFilterPanel(picks, onDismiss, send, onClear) { day = it }
  }
  day?.let { picked ->
    val from = picked == TaskDay.Since
    DayDialog(if (from) since else until, if (from) picks.onSince else picks.onUntil) { day = null }
  }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun DayDialog(value: String, onPick: (String) -> Unit, onClose: () -> Unit) {
  val state = rememberDatePickerState(initialSelectedDateMillis = dayMillis(value))
  DatePickerDialog(
    onDismissRequest = onClose,
    confirmButton = {
      TextButton({
        state.selectedDateMillis?.let { onPick(dayValue(it)) }
        onClose()
      }) {
        Text("OK")
      }
    },
    dismissButton = {
      Row {
        TextButton({
          onPick("")
          onClose()
        }) {
          Text("Any day")
        }
        TextButton(onClose) { Text("Cancel") }
      }
    }
  ) {
    DatePicker(state, Modifier.verticalScroll(rememberScrollState()))
  }
}

@Composable
private fun Pick(label: String, picked: Boolean, onPick: () -> Unit) {
  val hand = LocalHand.current
  val shape = MaterialTheme.shapes.medium
  Box(
    Modifier.heightIn(min = 48.dp)
      .widthIn(min = 48.dp)
      .clip(shape)
      .background(if (picked) hand.fill(Tone.Accent) else hand.bg)
      .border(1.dp, if (picked) hand.ink(Tone.Accent) else hand.lineStrong, shape)
      .selectable(picked, role = Role.RadioButton, onClick = onPick)
      .padding(horizontal = 14.dp, vertical = 8.dp),
    contentAlignment = Alignment.Center
  ) {
    Text(label, color = if (picked) hand.ink(Tone.Accent) else hand.fg, style = type.bodyMedium)
  }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Picks(name: String, options: List<Pair<String, String>>, value: String, onPick: (String) -> Unit) {
  Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
    Label(name, LocalHand.current.muted)
    FlowRow(
      Modifier.fillMaxWidth().selectableGroup(),
      horizontalArrangement = Arrangement.spacedBy(8.dp),
      verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      for ((key, text) in options) Pick(text, key == value) { onPick(key) }
    }
  }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun TaskFilterPanel(
  ui: TaskSearchUi,
  onClose: () -> Unit,
  onShow: () -> Unit,
  onClear: () -> Unit,
  onDay: (TaskDay) -> Unit
) {
  val form = ui.state.form
  Column(Modifier.fillMaxWidth()) {
    Row(
      Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp, top = 4.dp),
      verticalAlignment = Alignment.CenterVertically
    ) {
      Text("Filter tasks", Modifier.weight(1f).semantics { heading() }, style = type.titleMedium)
      IconButton(onClose, Modifier.size(48.dp)) { Icon(HandIcons.Close, "Close", Modifier.size(20.dp)) }
    }
    Column(
      Modifier.weight(1f, fill = false).verticalScroll(rememberScrollState()).padding(16.dp, 4.dp),
      verticalArrangement = Arrangement.spacedBy(16.dp)
    ) {
      Picks("Status", STATUS_CHOICES, form.status, ui.onStatus)
      if (ui.state.projects.size > 1) {
        Picks("Project", listOf("" to "All projects") + ui.state.projects.map { it to it }, form.project, ui.onProject)
      }
      Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Label("Dates", LocalHand.current.muted)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
          Action(
            "From ${if (form.since.isEmpty()) "any day" else dayLabel(form.since)}",
            { onDay(TaskDay.Since) },
            Modifier.heightIn(min = 48.dp)
          )
          Action(
            "To ${if (form.until.isEmpty()) "any day" else dayLabel(form.until)}",
            { onDay(TaskDay.Until) },
            Modifier.heightIn(min = 48.dp)
          )
        }
      }
    }
    Row(
      Modifier.fillMaxWidth().padding(16.dp, 12.dp),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
      Action(
        "Clear",
        onClear,
        Modifier.heightIn(min = 48.dp),
        enabled = ui.state.applied != null || form != TaskSearchForm()
      )
      Button(
        onShow,
        Modifier.weight(1f).heightIn(min = 48.dp),
        enabled = !ui.state.busy,
        shape = MaterialTheme.shapes.medium
      ) {
        Text(if (ui.state.busy) "Searching…" else "Show tasks", style = type.titleMedium)
      }
    }
  }
}
