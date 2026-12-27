package io.github.atqamz.handcompanion

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun SectionHead(text: String) {
  Text(
    text,
    Modifier.fillMaxWidth().padding(16.dp, 20.dp, 16.dp, 4.dp).semantics { heading() },
    color = LocalHand.current.muted,
    style = type.labelLarge
  )
}

@Composable
internal fun PageHead(ref: String, onBack: () -> Unit, onAsk: (() -> Unit)?) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().height(56.dp).padding(end = 16.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    IconButton(onBack) { Icon(HandIcons.Back, "Back", Modifier.size(20.dp)) }
    Text(ref, Modifier.weight(1f), color = hand.muted, style = type.titleMedium)
    onAsk?.let { Action("Ask about this", it, Modifier.heightIn(min = 48.dp)) }
  }
  HorizontalDivider(color = hand.line)
}

@Composable
internal fun RowChevron() {
  Icon(
    HandIcons.Chevron,
    null,
    Modifier.size(16.dp).rotate(-90f),
    LocalHand.current.muted
  )
}

@Composable
private fun Problem(text: String) {
  Text(
    text,
    Modifier.fillMaxWidth()
      .padding(12.dp)
      .semantics { liveRegion = LiveRegionMode.Polite },
    color = LocalHand.current.ink(Tone.Fail),
    style = type.bodyMedium
  )
}

@Composable
private fun TaskHead(detail: TaskDetail, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  val task = detail.task
  val meta =
    listOfNotNull(
        task.project.takeIf(String::isNotEmpty),
        detail.waits?.let(::waitsLine),
        localTime(task.updatedAt)?.let { "updated $it" }
      )
      .joinToString(" · ")
  Column(Modifier.fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
    Text(task.title, style = type.headlineMedium)
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
      val word = task.status.ifEmpty { detail.pill }
      val tone = stateTone(detail.pill.ifEmpty { task.status })
      if (word.isNotEmpty()) Chip(word, tone, 24, glyph(tone))
      if (meta.isNotEmpty())
        Text(
          meta,
          Modifier.weight(1f),
          color = hand.muted,
          style = type.bodySmall,
          maxLines = 2,
          overflow = TextOverflow.Ellipsis
        )
    }
    if (task.parent.isNotEmpty()) {
      Row(verticalAlignment = Alignment.CenterVertically) {
        Meta("Sub-task of ")
        Text(
          task.parent,
          Modifier.clickable { onTarget(ThreadTarget.Task(task.parent)) },
          color = hand.ink(Tone.Accent),
          style = HandMono
        )
      }
    }
    if (task.goal.isNotEmpty()) Text(task.goal, style = type.bodyLarge)
  }
  HorizontalDivider(color = hand.line)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun AskedCard(decision: TaskDecision, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  val shape = MaterialTheme.shapes.large
  val open = decision.status == "open"
  val show = { onTarget(ThreadTarget.Decision(decision.ref)) }
  Row(
    Modifier.fillMaxWidth()
      .padding(horizontal = 16.dp, vertical = 8.dp)
      .clip(shape)
      .border(1.dp, hand.line, shape)
      .clickable(onClick = show)
      .heightIn(min = 52.dp)
      .padding(12.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
      Text(decision.headline, style = type.titleMedium)
      answerLine(decision)?.let { Meta(it) }
      FlowRow(
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        itemVerticalAlignment = Alignment.CenterVertically
      ) {
        Chip(if (open) "decision" else decision.status, if (open) Tone.Wait else Tone.Neutral, 20)
        Text(decision.ref, color = hand.muted, style = HandMono)
        localTime(decision.createdAt)?.let { Meta(it) }
      }
    }
    if (open) {
      Button(
        show,
        Modifier.heightIn(min = 48.dp).semantics { contentDescription = "Answer ${decision.ref}" },
        shape = MaterialTheme.shapes.medium
      ) {
        Text("Answer", style = type.titleMedium)
      }
    }
  }
}

@Composable
internal fun Delivered(deliverable: TaskDeliverable, fleet: String, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  val target = deliverableTarget(deliverable)
  val badge = if (deliverable.kind == "file") fileBadge(deliverable.ref) else deliverable.kind.uppercase()
  Row(
    Modifier.fillMaxWidth()
      .clickable(enabled = target != ThreadTarget.None) { onTarget(target) }
      .heightIn(min = 48.dp)
      .padding(16.dp, 8.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Chip(badge, Tone.Neutral, 20)
    Column(Modifier.weight(1f)) {
      Text(
        deliverable.ref,
        maxLines = 2,
        overflow = TextOverflow.Ellipsis,
        color = if (target is ThreadTarget.Browser) hand.ink(Tone.Accent) else hand.fg,
        style = type.bodyLarge.copy(fontWeight = if (deliverable.kind == "file") FontWeight.Normal else FontWeight.SemiBold)
      )
    }
  }
}

@Composable
internal fun ReportCard(
  report: TaskReport,
  fleet: String,
  marking: Boolean,
  error: String?,
  onMarkRead: (String) -> Unit,
  onTarget: (ThreadTarget) -> Unit
) {
  val hand = LocalHand.current
  val shape = MaterialTheme.shapes.large
  val titled = remember(report) { titled(report) }
  Column(
    Modifier.fillMaxWidth()
      .padding(horizontal = 16.dp, vertical = 8.dp)
      .clip(shape)
      .border(1.dp, hand.line, shape)
  ) {
    Column(
      Modifier.fillMaxWidth()
        .background(hand.fill(reportFill(report.status)))
        .clickable { onTarget(reportTarget(report)) }
        .padding(12.dp),
      verticalArrangement = Arrangement.spacedBy(6.dp)
    ) {
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(report.ref, color = hand.muted, style = HandMono)
        Text(
          annotated(markdownInline(shown(report.summary)), fleet, onTarget),
          Modifier.weight(1f),
          maxLines = if (titled) Int.MAX_VALUE else 2,
          overflow = TextOverflow.Ellipsis,
          style = type.titleMedium
        )
        if (report.ackedAt.isEmpty()) {
          Action(
            if (marking) "Marking…" else "Mark read",
            { onMarkRead(report.ref) },
            Modifier.heightIn(min = 48.dp).semantics { contentDescription = if (marking) "Marking ${report.ref}" else "Mark ${report.ref} read" },
            enabled = !marking
          )
        } else {
          Meta("read by ${report.ackedBy.ifEmpty { "the Board" }}")
        }
      }
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        if (report.attempt.isNotEmpty()) {
          Meta("from ")
          Text(
            report.attempt,
            Modifier.clickable { onTarget(refTarget(report.attempt)) },
            color = hand.ink(Tone.Accent),
            style = HandMono
          )
        }
        Chip(report.status, reportTone(report.status), 20)
        localTime(report.createdAt)?.let { Meta(it) }
      }
    }
    val body = if (titled) reportRest(report.body) else report.body
    if (body.isNotEmpty()) {
      val blocks = remember(body) { markdownWithPictures(body) }
      Column(Modifier.padding(12.dp, 12.dp, 12.dp, 2.dp)) { MarkdownBody(blocks, fleet, onTarget) }
    }
    error?.let { Problem(it) }
  }
}

private fun answerLine(decision: TaskDecision): String? {
  val lines = decision.answer.trim().lineSequence()
  val first = lines.firstOrNull().orEmpty()
  return if (first.isEmpty()) null else if (lines.drop(1).any(String::isNotBlank)) "$first …" else first
}

@Composable
private fun DecisionRow(decision: TaskDecision, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .clickable { onTarget(ThreadTarget.Decision(decision.ref)) }
      .heightIn(min = 48.dp)
      .padding(16.dp, 10.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text(decision.ref, color = hand.muted, style = HandMono)
    Column(Modifier.weight(1f)) {
      Text(decision.headline, style = type.bodyLarge)
      val answer = answerLine(decision)
      when {
        answer != null -> Meta(answer)
        decision.status == "open" -> Label("Answer", hand.ink(Tone.Accent))
      }
    }
    RowChevron()
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun AttemptRow(attempt: TaskAttempt, task: String, fleet: String, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .clickable { onTarget(refTarget(attempt.ref)) }
      .heightIn(min = 52.dp)
      .padding(16.dp, 8.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(
      stateGlyph(attempt.state),
      null,
      Modifier.size(20.dp),
      hand.ink(stateTone(attempt.state))
    )
    Text(attempt.ref, color = hand.muted, style = HandMono)
    Column(Modifier.weight(1f)) {
      Text(attemptTitle(attempt), maxLines = 1, overflow = TextOverflow.Ellipsis, style = type.bodyLarge)
      Meta(attemptMeta(attempt))
    }
    RowChevron()
  }
  HorizontalDivider(color = hand.line)
}

@Composable
internal fun EventRow(event: TaskEvent) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth().padding(16.dp, 8.dp),
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Text(
      localTime(event.at) ?: event.at,
      Modifier.width(48.dp),
      color = hand.muted,
      style = HandMono
    )
    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
      Text(eventWords(event.kind), style = type.bodyMedium.copy(fontWeight = FontWeight.SemiBold))
      if (event.detail.isNotEmpty()) Text(shown(event.detail), color = hand.muted, style = type.bodySmall)
    }
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun ChildRow(child: TaskRow, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .clickable { onTarget(ThreadTarget.Task(child.ref)) }
      .heightIn(min = 48.dp)
      .padding(16.dp, 8.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(12.dp)
  ) {
    Icon(stateGlyph(child.state), null, Modifier.size(20.dp), hand.ink(stateTone(child.state)))
    Text(child.ref, color = hand.muted, style = HandMono)
    Text(child.title, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis, style = type.bodyLarge)
    if (child.status.isNotEmpty()) Meta(child.status)
    RowChevron()
  }
  HorizontalDivider(color = hand.line)
}

private const val TITLE_CHARS = 80

private fun titled(report: TaskReport): Boolean =
  report.summary.length <= TITLE_CHARS &&
    (markdownWithPictures(report.body).firstOrNull() as? MdParagraph)?.lines?.first() == markdownInline(report.summary)

@Composable
private fun HistoryHead(events: List<TaskEvent>, more: Boolean, open: Boolean, onToggle: () -> Unit) {
  val hand = LocalHand.current
  val count =
    when {
      more -> "latest ${events.size} events"
      events.size == 1 -> "1 event"
      else -> "${events.size} events"
    }
  val last = events.maxByOrNull { it.seq }?.let { localTime(it.at) }
  Row(
    Modifier.fillMaxWidth()
      .clickable(onClick = onToggle)
      .semantics {
        heading()
        stateDescription = if (open) "Expanded" else "Collapsed"
      }
      .heightIn(min = 48.dp)
      .padding(16.dp, 12.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text("History", color = hand.muted, style = type.labelLarge)
    Text(
      listOfNotNull(count, last?.let { "last $it" }).joinToString(", "),
      Modifier.weight(1f),
      color = hand.muted,
      style = type.bodySmall,
      textAlign = TextAlign.End
    )
    Icon(HandIcons.Chevron, null, Modifier.size(16.dp).rotate(if (open) 180f else 0f), hand.muted)
  }
  HorizontalDivider(color = hand.line)
}

@Composable
private fun TaskContent(
  fleet: String,
  ref: String,
  state: TaskState,
  onMarkRead: (String) -> Unit,
  onTarget: (ThreadTarget) -> Unit,
  onHistory: () -> Unit
) {
  val detail = state.detail ?: return
  val hand = LocalHand.current
  val first = state.waiting.mapTo(HashSet()) { it.ref }
  val reports = detail.reports.filter { it.ref !in first }
  val decisions = detail.decisions.filter { it.ref !in first }
  LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 24.dp)) {
    item(key = "head") { TaskHead(detail, onTarget) }
    if (state.waiting.isNotEmpty()) {
      item(key = "waiting-head") {
        val still =
          state.waiting.any {
            when (it) {
              is Waiting.Asked -> it.decision.status == "open"
              is Waiting.Unread -> it.report.ackedAt.isEmpty()
            }
          }
        SectionHead(if (still) "Waiting for you" else "Nothing waiting")
      }
      items(state.waiting, key = { "waiting:${it.ref}" }) { item ->
        when (item) {
          is Waiting.Asked -> AskedCard(item.decision, onTarget)
          is Waiting.Unread ->
            ReportCard(
              item.report,
              fleet,
              item.ref in state.marking,
              state.errors[item.ref],
              onMarkRead,
              onTarget
            )
        }
      }
    }
    if (detail.delivered.isNotEmpty()) {
      item(key = "delivered-head") { SectionHead("Delivered") }
      items(detail.delivered, key = { "delivered:${it.kind}:${it.ref}" }) { Delivered(it, fleet, onTarget) }
    }
    if (detail.children.isNotEmpty()) {
      item(key = "children-head") { SectionHead("Sub-tasks") }
      items(detail.children, key = { "child:${it.ref}" }) { ChildRow(it, onTarget) }
    }
    if (reports.isNotEmpty() || detail.moreReports) {
      item(key = "reports-head") { SectionHead("Reports") }
      items(reports, key = { "report:${it.ref}" }) { report ->
        ReportCard(
          report,
          fleet,
          report.ref in state.marking,
          state.errors[report.ref],
          onMarkRead,
          onTarget
        )
      }
      if (detail.moreReports) item(key = "reports-more") {
        Box(Modifier.padding(16.dp, 4.dp)) { Meta("Older reports are not shown.") }
      }
    }
    if (decisions.isNotEmpty()) {
      item(key = "decisions-head") { SectionHead("Decisions") }
      items(decisions, key = { "decision-row:${it.ref}" }) { DecisionRow(it, onTarget) }
    }
    if (detail.attempts.isNotEmpty()) {
      item(key = "attempts-head") { SectionHead("Attempts") }
      items(detail.attempts, key = { "attempt:${it.ref}" }) { AttemptRow(it, ref, fleet, onTarget) }
    }
    if (detail.events.isNotEmpty()) {
      item(key = "history") { HistoryHead(detail.events, detail.moreEvents, state.history, onHistory) }
      if (state.history) items(detail.events, key = { "event:${it.seq}" }) { EventRow(it) }
    }
    state.notice?.let { text ->
      item(key = "notice") {
        Text(
          text,
          Modifier.fillMaxWidth()
            .padding(16.dp)
            .semantics { liveRegion = LiveRegionMode.Polite },
          color = hand.muted,
          style = type.bodyMedium
        )
      }
    }
  }
}

@Composable
private fun TaskFailed(ref: String, onRetry: () -> Unit) {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    PageMessage("Couldn't read $ref.", "The Board's answer was not read.")
    Action("Retry", onRetry)
  }
}

@Composable
private fun TaskRefused(message: String, onBack: () -> Unit) {
  Column(
    Modifier.fillMaxSize().padding(32.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp, Alignment.CenterVertically),
    horizontalAlignment = Alignment.CenterHorizontally
  ) {
    PageMessage(message, "The Board does not have this task.")
    Action("Back", onBack)
  }
}

@Composable
fun TaskScreen(
  fleet: String,
  ref: String,
  state: TaskState,
  onBack: () -> Unit,
  onRetry: () -> Unit,
  onMarkRead: (String) -> Unit,
  onTarget: (ThreadTarget) -> Unit,
  onHistory: () -> Unit = {},
  onAsk: () -> Unit = {}
) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxSize().safeDrawingPadding()) {
    PageHead(ref, onBack, onAsk.takeIf { !state.unpaired && taskBody(state) == TaskBody.Content })
    Box(Modifier.weight(1f)) {
      when {
        state.unpaired ->
          Column(Modifier.fillMaxSize().padding(32.dp), Arrangement.Center, Alignment.CenterHorizontally) {
            PageMessage(
              "No longer paired",
              "Pair this Companion again in the Hand window on the host.",
              hand.ink(Tone.Fail),
              0.dp
            )
          }
        else ->
          when (taskBody(state)) {
            TaskBody.Loading -> Loading()
            TaskBody.Failed -> TaskFailed(ref, onRetry)
            TaskBody.Refused -> TaskRefused(state.refused.orEmpty(), onBack)
            TaskBody.Content ->
              TaskContent(fleet, ref, state, onMarkRead, onTarget, onHistory)
          }
      }
    }
  }
}
