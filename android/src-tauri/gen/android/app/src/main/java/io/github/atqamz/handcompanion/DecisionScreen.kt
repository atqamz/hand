package io.github.atqamz.handcompanion

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp

@Composable
private fun KeyDot(key: String, on: Boolean, multi: Boolean) {
  val hand = LocalHand.current
  val accent = hand.ink(Tone.Accent)
  val shape = if (multi) RoundedCornerShape(4.dp) else CircleShape
  Box(
    Modifier.size(28.dp)
      .background(if (on) accent else Color.Transparent, shape)
      .border(BorderStroke(1.5.dp, if (on) accent else hand.lineStrong), shape),
    contentAlignment = Alignment.Center
  ) {
    Text(key, color = if (on) hand.bg else hand.fg, style = type.labelMedium)
  }
}

@Composable
private fun Options(
  options: List<ChoiceOption>,
  checked: Set<String>,
  multi: Boolean,
  answered: Boolean,
  onPick: (String) -> Unit,
  fleet: String,
  onTarget: (ThreadTarget) -> Unit
) {
  val hand = LocalHand.current
  val shape = MaterialTheme.shapes.large
  val group = if (multi) Modifier else Modifier.selectableGroup()
  Column(Modifier.fillMaxWidth().clip(shape).border(1.dp, hand.line, shape).then(group)) {
    options.forEachIndexed { index, option ->
      val on = option.key in checked
      val selection =
        if (multi) Modifier.toggleable(on, !answered, Role.Checkbox) { onPick(option.key) }
        else Modifier.selectable(on, !answered, Role.RadioButton) { onPick(option.key) }
      if (index > 0) HorizontalDivider(color = hand.line)
      Row(
        Modifier.fillMaxWidth()
          .background(if (on) hand.fill(Tone.Accent) else Color.Transparent)
          .then(selection)
          .heightIn(min = 48.dp)
          .padding(16.dp, 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp)
      ) {
        KeyDot(option.key, on, multi)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
          Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(
              option.label,
              Modifier.weight(1f, fill = false),
              color = if (answered && !on) hand.muted else hand.fg,
              style = type.titleMedium
            )
            when {
              answered && on -> Chip("Your answer", Tone.Accent, 20)
              option.recommended -> Chip("Recommended", Tone.Pass, 20)
            }
          }
          if (option.note.isNotEmpty()) Text(option.note, color = hand.muted, style = type.bodyMedium)
          option.picture?.let { PictureBlock(fleet, it, onTarget, Modifier.fillMaxWidth()) }
        }
      }
    }
  }
}

@Composable
private fun MergeApproval(pr: DecisionPr) {
  Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
    Meta("Merge approval for ${pr.commit}")
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
      Chip(checksText(pr.checks), checksTone(pr.checks), 24)
      if (pr.override) Chip("override", Tone.Wait, 24)
    }
  }
}

@Composable
private fun Problem(text: String) =
  Text(
    text,
    Modifier.semantics { liveRegion = LiveRegionMode.Polite },
    color = LocalHand.current.ink(Tone.Fail),
    style = type.bodyMedium
  )

@Composable
private fun Answered(detail: DecisionDetail) {
  val hand = LocalHand.current
  val info = detail.decision
  val by = if (info.answeredBy.isEmpty()) "" else " by ${info.answeredBy}"
  Meta(if (info.status == "withdrawn") "Withdrawn by the supervisor" else "Answered$by")
  val note = answerNote(detail.options, info.answer, info.pr)
  if (note.isNotEmpty()) {
    Text(
      note,
      Modifier.fillMaxWidth().background(hand.panel, MaterialTheme.shapes.large).padding(12.dp),
      style = type.bodyMedium
    )
  }
}

@Composable
private fun Explanation(
  ref: String,
  body: String,
  answered: Boolean,
  fleet: String,
  onTarget: (ThreadTarget) -> Unit
) {
  val question =
    remember(body, answered) { if (answered) Question(markdownWithPictures(body)) else splitQuestion(body) }
  var opened by rememberSaveable(fleet, ref) { mutableStateOf(false) }
  MaterialTheme(typography = type.copy(bodyMedium = type.bodyLarge)) {
    Column {
      if (question.lead.isNotEmpty()) {
        MarkdownBody(question.lead, fleet, onTarget)
        if (question.rest.isNotEmpty()) Fold(question, opened, fleet, onTarget) { opened = !opened }
        if (question.warning.isNotEmpty()) Warning(question.warning, fleet, onTarget)
      } else {
        if (question.warning.isNotEmpty()) Warning(question.warning, fleet, onTarget)
        if (question.rest.isNotEmpty()) Fold(question, opened, fleet, onTarget) { opened = !opened }
      }
      if (question.pictures.isNotEmpty()) MarkdownBody(question.pictures, fleet, onTarget)
    }
  }
}

@Composable
private fun Fold(
  question: Question,
  opened: Boolean,
  fleet: String,
  onTarget: (ThreadTarget) -> Unit,
  onToggle: () -> Unit
) {
  val accent = LocalHand.current.ink(Tone.Accent)
  Row(
    Modifier.fillMaxWidth()
      .clickable(role = Role.Button, onClick = onToggle)
      .semantics { stateDescription = if (opened) "Expanded" else "Collapsed" }
      .heightIn(min = 48.dp)
      .padding(vertical = 4.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(8.dp)
  ) {
    Text(question.foldLabel, Modifier.weight(1f, fill = false), color = accent, style = type.titleMedium)
    Icon(HandIcons.Chevron, null, Modifier.size(16.dp).rotate(if (opened) 180f else 0f), accent)
  }
  if (opened) MarkdownBody(question.rest, fleet, onTarget)
}

@Composable
private fun Warning(blocks: List<MdBlock>, fleet: String, onTarget: (ThreadTarget) -> Unit) {
  val hand = LocalHand.current
  Row(
    Modifier.fillMaxWidth()
      .background(hand.fill(Tone.Wait), MaterialTheme.shapes.large)
      .padding(12.dp, 12.dp, 12.dp, 2.dp),
    horizontalArrangement = Arrangement.spacedBy(10.dp)
  ) {
    Icon(HandIcons.Warning, "Warning", Modifier.size(20.dp), hand.ink(Tone.Wait))
    Box(Modifier.weight(1f)) { MarkdownBody(blocks, fleet, onTarget) }
  }
}

@Composable
fun ChoiceForm(
  ref: String,
  state: DecisionState,
  onPick: (String) -> Unit,
  onNote: (String) -> Unit,
  onSend: () -> Unit,
  onRetry: () -> Unit,
  fleet: String = "",
  onTarget: (ThreadTarget) -> Unit = {},
  pictures: PictureAttach? = null,
  onOpen: (() -> Unit)? = null
) {
  val detail = state.detail
  val hand = LocalHand.current
  when {
    state.unpaired -> Text("No longer paired", color = hand.ink(Tone.Fail), style = type.titleMedium)
    detail == null -> if (state.failed) BandView(Band("Could not read $ref."), onRetry)
    else ->
      Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Explanation(ref, prose(detail.body, detail.options), state.answered, fleet, onTarget)
        detail.decision.pr?.let { MergeApproval(it) }
        val multi = detail.decision.multi
        if (state.answered) {
          state.message?.let { Problem(it) }
          Options(
            detail.options,
            chosenKeys(detail.options, detail.decision.answer, multi, detail.decision.pr).toSet(),
            multi,
            true,
            onPick,
            fleet,
            onTarget
          )
          Answered(detail)
        } else {
          val checked = if (multi) state.picks.toSet() else setOfNotNull(state.picked)
          Options(detail.options, checked, multi, false, onPick, fleet, onTarget)
          OutlinedTextField(
            state.note,
            onNote,
            Modifier.fillMaxWidth(),
            enabled = !state.sending,
            placeholder = {
              Text(
                when {
                  state.other -> "Write your answer"
                  detail.options.isEmpty() -> "Your answer"
                  else -> "Add a note (optional)"
                }
              )
            },
            shape = MaterialTheme.shapes.medium
          )
          if (state.pictures && pictures != null) {
            if (state.attached.isNotEmpty() || state.uploading.isNotEmpty()) {
              AttachChips(state.attached, state.uploading, !state.sending, pictures.onDetach, numbered = false)
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
              AttachMenu("Add picture", pictures.actions, !state.sending && state.attached.size + state.uploading.size < MAX_ATTACHED, true)
              if (state.attachError.isNotEmpty()) Problem(state.attachError)
            }
          }
          Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Button(
              onSend,
              Modifier.weight(1f).heightIn(min = 48.dp),
              enabled = !state.sending && state.ready,
              shape = MaterialTheme.shapes.medium
            ) {
              Text(state.sendLabel, textAlign = TextAlign.Center)
            }
            onOpen?.let { Action("Open $ref", it, Modifier.height(48.dp)) }
          }
          state.message?.let { Problem(it) }
        }
      }
  }
}

@Composable
fun DecisionScreen(
  ref: String,
  state: DecisionState,
  onBack: () -> Unit,
  onPick: (String) -> Unit,
  onNote: (String) -> Unit,
  onSend: () -> Unit,
  onRetry: () -> Unit,
  fleet: String = "",
  onTarget: (ThreadTarget) -> Unit = {},
  pictures: PictureAttach? = null,
  onAsk: () -> Unit = {},
  bar: @Composable () -> Unit = {}
) {
  val hand = LocalHand.current
  Column(Modifier.fillMaxSize().safeDrawingPadding()) {
    PageHead(ref, onBack, onAsk.takeIf { !state.unpaired && state.detail != null })
    Column(
      Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(16.dp),
      verticalArrangement = Arrangement.spacedBy(16.dp)
    ) {
      state.detail?.let { detail ->
        val info = detail.decision
        Text(info.headline, style = type.headlineMedium)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
          Chip(info.status, if (info.status == "open") Tone.Wait else Tone.Neutral, 24)
          info.createdAt?.let(::localTime)?.let { Meta(it) }
        }
        Row(
          Modifier.fillMaxWidth()
            .clickable(role = Role.Button) { onTarget(ThreadTarget.Task(detail.task.ref)) }
            .heightIn(min = 48.dp),
          verticalAlignment = Alignment.CenterVertically,
          horizontalArrangement = Arrangement.spacedBy(8.dp)
        ) {
          Text(
            buildAnnotatedString {
              withStyle(SpanStyle(color = hand.muted)) { append("for ") }
              append("${detail.task.ref} ${detail.task.title}")
            },
            Modifier.weight(1f),
            color = hand.ink(Tone.Accent),
            style = type.bodyMedium
          )
          RowChevron()
        }
      }
      ChoiceForm(ref, state, onPick, onNote, onSend, onRetry, fleet, onTarget, pictures)
    }
    bar()
  }
}
