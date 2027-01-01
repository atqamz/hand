package io.github.atqamz.handcompanion

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedIconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.TextButton
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal fun stateGlyph(state: String) =
  when (state) {
    "failing" -> HandIcons.Failure
    "waiting", "unreachable" -> HandIcons.Waiting
    "running" -> HandIcons.Running
    "passing" -> HandIcons.Passing
    else -> HandIcons.Idle
  }

fun taskMeta(line: TaskLine, machines: List<Machine> = emptyList()): String =
  listOfNotNull(
    rowState(line.task, machines).takeIf(String::isNotEmpty),
    machineOf(line.task).takeIf(String::isNotEmpty),
    line.under?.let { "under $it" },
    line.task.waits?.let(::waitsLine)
  ).joinToString(" · ")

@Composable
private fun GroupHead(group: TaskGroup) {
  Row(
    Modifier.fillMaxWidth().padding(16.dp, 16.dp, 16.dp, 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text(
      group.name,
      Modifier.semantics { heading() },
      color = LocalHand.current.muted,
      style = type.labelLarge
    )
    Chip("${group.count}", Tone.Neutral, 20)
  }
}

@Composable
private fun TaskLineRow(line: TaskLine, machines: List<Machine>, onOpen: (String) -> Unit) {
  val hand = LocalHand.current
  val state = rowState(line.task, machines)
  Row(
    Modifier.fillMaxWidth()
      .heightIn(min = 48.dp)
      .clickable { onOpen(line.task.ref) }
      .padding(start = (16 + line.depth * 20).dp, end = 16.dp, top = 6.dp, bottom = 6.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(stateGlyph(state), null, Modifier.size(20.dp), hand.ink(stateTone(state)))
    Text(line.task.ref, color = hand.muted, style = HandMono)
    Column(Modifier.weight(1f)) {
      Text(line.task.title, maxLines = 1, overflow = TextOverflow.Ellipsis, style = type.bodyLarge)
      val meta = taskMeta(line, machines)
      if (meta.isNotEmpty()) {
        Text(
          meta,
          color = hand.muted,
          style = type.bodySmall,
          maxLines = if (machineOf(line.task).isEmpty()) 1 else 2,
          overflow = TextOverflow.Ellipsis
        )
      }
    }
  }
}

@Composable
private fun MachineRows(machines: List<Machine>) {
  val hand = LocalHand.current
  Column {
    Text(
      "Machines",
      Modifier.padding(16.dp, 16.dp, 16.dp, 4.dp).semantics { heading() },
      color = hand.muted,
      style = type.labelLarge
    )
    for (machine in machines) {
      Row(
        Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}.padding(16.dp, 6.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp)
      ) {
        Text(
          machine.name,
          Modifier.widthIn(max = 160.dp),
          maxLines = 1,
          overflow = TextOverflow.Ellipsis,
          style = type.bodyMedium
        )
        Text(
          machineLine(machine),
          Modifier.weight(1f),
          color = if (machine.away) hand.ink(Tone.Fail) else hand.muted,
          style = type.bodyMedium
        )
      }
    }
  }
}

@Composable
private fun TasksFailed(onRetry: () -> Unit) {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text("Couldn't load tasks.", style = type.titleMedium)
    Meta("The Board's answer was not read.")
    Action("Retry", onRetry)
  }
}

@Composable
private fun TasksEmpty() {
  Box(Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
    Meta("No tasks yet.")
  }
}

private fun LazyListScope.taskItems(
  tasks: TasksState,
  machines: List<Machine>,
  onOpen: (String) -> Unit,
  onShowAll: () -> Unit
) {
  val active = tasks.groups.indexOfFirst { it.name == "Active" }
  fun machineItem() {
    if (machines.isNotEmpty()) item(key = "machines") { MachineRows(machines) }
  }
  if (active < 0) machineItem()
  for ((index, group) in tasks.groups.withIndex()) {
    item(key = "group:${group.name}") { GroupHead(group) }
    items(lines(group), key = { "task:${it.task.ref}" }) { TaskLineRow(it, machines, onOpen) }
    if (index == active) machineItem()
  }
  tasksHidden(tasks)?.let { label ->
    item(key = "tasks-hidden") { Box(Modifier.padding(16.dp, 16.dp, 16.dp, 4.dp)) { Meta(label) } }
  }
  tasksFooter(tasks)?.let { label ->
    item(key = "tasks-footer") { Action(label, onShowAll, Modifier.padding(16.dp)) }
  }
}

@Composable
private fun TaskList(tasks: TasksState, machines: List<Machine>, onOpen: (String) -> Unit, onShowAll: () -> Unit) {
  LazyColumn(Modifier.fillMaxSize()) { taskItems(tasks, machines, onOpen, onShowAll) }
}

internal val STATUS_CHOICES =
  listOf(
    "" to "Default",
    "finished" to "Done and abandoned",
    "all" to "Every status",
    "done" to "Done",
    "abandoned" to "Abandoned",
    "active" to "Active",
    "inbox" to "Inbox"
  )

internal fun statusLabel(value: String) = STATUS_CHOICES.firstOrNull { it.first == value }?.second ?: value

class TaskSearchUi(
  val state: TaskSearchState,
  val onQ: (String) -> Unit = {},
  val onStatus: (String) -> Unit = {},
  val onProject: (String) -> Unit = {},
  val onSince: (String) -> Unit = {},
  val onUntil: (String) -> Unit = {},
  val onSearch: () -> Unit = {},
  val onClear: () -> Unit = {},
  val onPage: (Int) -> Unit = {},
  val onRetry: () -> Unit = {}
)

internal fun searchMeta(row: TaskSearchRow, projects: Int): String =
  listOfNotNull(
    row.state.takeIf(String::isNotEmpty),
    row.parent.takeIf(String::isNotEmpty)?.let { "under $it" },
    row.waits?.let(::waitsLine),
    row.project.takeIf { projects > 1 && it.isNotEmpty() },
    row.openDecisions.takeIf { it > 0 }?.let { "$it open ${if (it == 1) "decision" else "decisions"}" }
  ).joinToString(" · ")

internal fun filterSummary(query: TaskSearchQuery): String {
  val since = query.since.takeIf(String::isNotEmpty)?.let(::dayLabel)
  val until = query.until.takeIf(String::isNotEmpty)?.let(::dayLabel)
  return listOfNotNull(
    query.q.takeIf(String::isNotEmpty)?.let { "“$it”" },
    query.status.takeIf(String::isNotEmpty)?.let(::statusLabel),
    query.project.takeIf(String::isNotEmpty),
    when {
      since != null && until != null -> "$since – $until"
      since != null -> "from $since"
      until != null -> "to $until"
      else -> null
    }
  ).joinToString(" · ")
}

@Composable
private fun SearchBar(ui: TaskSearchUi, onFilters: () -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().padding(16.dp, 4.dp, 16.dp, 0.dp),
    verticalAlignment = Alignment.Bottom,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    OutlinedTextField(
      ui.state.form.q,
      ui.onQ,
      Modifier.weight(1f),
      label = { Text("Search tasks") },
      placeholder = { Text("Title, goal or ref") },
      leadingIcon = {
        IconButton(ui.onSearch, Modifier.size(48.dp), enabled = !ui.state.busy) { Icon(HandIcons.Search, "Search", Modifier.size(20.dp)) }
      },
      singleLine = true,
      keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
      keyboardActions = KeyboardActions(onSearch = { ui.onSearch() }),
      shape = MaterialTheme.shapes.medium
    )
    OutlinedIconButton(
      onFilters,
      Modifier.size(56.dp),
      shape = MaterialTheme.shapes.medium,
      border = BorderStroke(1.dp, hand.lineStrong)
    ) {
      Icon(HandIcons.Filter, "Filters", Modifier.size(20.dp), hand.fg)
    }
  }
}

@Composable
private fun ActiveFilter(state: TaskSearchState, onClear: () -> Unit) {
  val applied = state.applied ?: return
  val count = state.result?.let { "${it.total} ${if (it.total == 1) "task" else "tasks"}" }
  Row(
    Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Column(Modifier.weight(1f)) {
      Meta(listOfNotNull(count, filterSummary(applied)).joinToString(" · "))
      state.stale?.takeIf { state.result != null }?.let {
        Text(
          "Stale · $it",
          Modifier.semantics { liveRegion = LiveRegionMode.Polite },
          color = LocalHand.current.ink(Tone.Wait),
          style = type.bodySmall
        )
      }
    }
    TextButton(onClear, Modifier.heightIn(min = 48.dp)) { Text("Clear") }
  }
}

@Composable
private fun SearchRow(row: TaskSearchRow, projects: Int, onOpen: (String) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable { onOpen(row.ref) }.padding(16.dp, 6.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(stateGlyph(row.state), null, Modifier.size(20.dp), hand.ink(stateTone(row.state)))
    Text(row.ref, color = hand.muted, style = HandMono)
    Column(Modifier.weight(1f)) {
      Text(row.title, maxLines = 1, overflow = TextOverflow.Ellipsis, style = type.bodyLarge)
      val meta = searchMeta(row, projects)
      if (meta.isNotEmpty()) {
        Text(meta, color = hand.muted, style = type.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
      }
    }
  }
}

@Composable
private fun SearchPager(ui: TaskSearchUi) {
  val result = ui.state.result ?: return
  if (result.pages <= 1 && result.page <= 1) return
  Row(
    Modifier.fillMaxWidth().padding(16.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Action("Previous", { ui.onPage(result.page - 1) }, enabled = result.page > 1 && !ui.state.busy)
    Text("Page ${result.page} of ${result.pages}", Modifier.weight(1f), color = LocalHand.current.muted, style = type.bodySmall)
    Action("Next", { ui.onPage(result.page + 1) }, enabled = result.page < result.pages && !ui.state.busy)
  }
}

@Composable
private fun SearchFailed(message: String, onRetry: (() -> Unit)?) {
  Column(
    Modifier.fillMaxWidth().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    Text("The tasks could not be searched", style = type.titleMedium)
    Meta(message)
    if (onRetry != null) Action("Retry", onRetry)
  }
}

@Composable
private fun SearchTasks(
  state: FleetState,
  ui: TaskSearchUi,
  onOpen: (String) -> Unit,
  onShowAll: () -> Unit,
  onRetry: () -> Unit
) {
  val search = ui.state
  var filtering by rememberSaveable { mutableStateOf(false) }
  if (filtering) {
    TaskFilterSheet(
      ui,
      onDismiss = { filtering = false },
      onShow = {
        ui.onSearch()
        filtering = false
      },
      onClear = {
        ui.onClear()
        filtering = false
      }
    )
  }
  LazyColumn(Modifier.fillMaxSize()) {
    item(key = "filters") {
      Column {
        SearchBar(ui) { filtering = true }
        ActiveFilter(search, ui.onClear)
      }
    }
    when (searchBody(search)) {
      SearchBody.Legacy ->
        when (tasksBody(state.tasks)) {
          TasksBody.Loading -> item(key = "loading") { Loading() }
          TasksBody.Failed -> item(key = "failed") { TasksFailed(onRetry) }
          TasksBody.Empty -> item(key = "empty") { TasksEmpty() }
          TasksBody.Rows -> taskItems(state.tasks, state.machines, onOpen, onShowAll)
        }
      SearchBody.Loading -> item(key = "searching") { Box(Modifier.padding(16.dp)) { Meta("Searching…") } }
      SearchBody.Failed -> item(key = "search-failed") { SearchFailed(search.error.orEmpty(), ui.onRetry.takeIf { search.retriable }) }
      SearchBody.Empty -> {
        item(key = "none") { Box(Modifier.padding(16.dp)) { Meta("No tasks match.") } }
        item(key = "pager") { SearchPager(ui) }
      }
      SearchBody.Rows -> {
        for (group in search.result?.groups.orEmpty()) {
          if (group.tasks.isEmpty()) continue
          item(key = "group:${group.name}") { SearchGroupHead(group) }
          items(group.tasks, key = { "found:${it.ref}" }) { SearchRow(it, search.projects.size, onOpen) }
        }
        item(key = "pager") { SearchPager(ui) }
      }
    }
  }
}

@Composable
private fun SearchGroupHead(group: TaskSearchGroup) {
  Row(
    Modifier.fillMaxWidth().padding(16.dp, 16.dp, 16.dp, 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text(group.name, Modifier.semantics { heading() }, color = LocalHand.current.muted, style = type.labelLarge)
    Chip("${group.count}", Tone.Neutral, 20)
  }
}

@Composable
fun TasksScreen(
  state: FleetState,
  onOpen: (String) -> Unit,
  onShowAll: () -> Unit,
  onRetry: () -> Unit,
  search: TaskSearchUi? = null
) {
  if (search?.state?.supported == true) return SearchTasks(state, search, onOpen, onShowAll, onRetry)
  val tasks = state.tasks
  when (tasksBody(tasks)) {
    TasksBody.Loading -> Loading()
    TasksBody.Failed -> TasksFailed(onRetry)
    TasksBody.Empty -> TasksEmpty()
    TasksBody.Rows -> TaskList(tasks, state.machines, onOpen, onShowAll)
  }
}
