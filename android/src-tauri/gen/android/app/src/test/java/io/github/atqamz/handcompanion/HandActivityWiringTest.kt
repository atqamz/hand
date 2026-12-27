package io.github.atqamz.handcompanion

import java.io.File
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

private val sources = "src/main/java/io/github/atqamz/handcompanion"

private fun body(source: String, signature: String): String {
  val start = source.indexOf(signature)
  check(start >= 0) { signature }
  val open = source.indexOf('{', start)
  var depth = 0
  var end = open
  do {
    when (source[end]) {
      '{' -> depth++
      '}' -> depth--
    }
    end++
  } while (depth > 0)
  return source.substring(open, end)
}

class HandActivityWiringTest {
  private val activity = File("$sources/HandActivity.kt").readText()
  private val notifier = File("$sources/Notifier.kt").readText()

  @Test
  fun aLandingSelectsItsTabBeforeTheFleetOpens() {
    assertTrue(activity.contains("val show = { id: String -> reveal(id, to.tab()) }"))
    val reveal = activity.substringAfter("val reveal = { id: String, tab: Tab? ->").substringBefore("val sharing = shared")
    assertTrue(reveal.indexOf("tab?.let { fleetModel(id).arrive(it) }") in 0 until reveal.indexOf("open = id"))
  }

  @Test
  fun aDocumentReleasesItsMediaWhenTheActivityStops() {
    assertTrue(
      body(activity, "private fun Doc(").contains("LifecycleEventEffect(Lifecycle.Event.ON_STOP) { model.release() }")
    )
  }

  @Test
  fun theThisPhoneScreenHandsEachCallbackToTheDialogUnderItsOwnName() {
    val screen = File("$sources/ThisPhoneScreen.kt").readText()
    val call = screen.substringAfter("phone.asking?.let {").substringBefore("\n}\n")
    for (line in listOf("onSignOut = onSignOut,", "onForget = onForget,", "onCancel = { onAsk(null) }")) {
      assertTrue(line, call.lines().any { it.trim() == line })
    }
    val dialog = body(screen, "internal fun SignOutDialog(")
    assertTrue(dialog.contains("signOutContent(asking, failure, signing, onSignOut = onSignOut, onForget = onForget, onCancel = onCancel)"))
    assertTrue(dialog.contains("onDismissRequest = { if (!signing) onCancel() },"))
    assertTrue(dialog.contains("confirmButton = content.confirm,"))
    assertTrue(dialog.contains("dismissButton = content.dismiss"))
  }

  @Test
  fun aStoreThatWillNotClearAfterASignOutChecksTheAlertsLikeAFailedForget() {
    val effect = activity.substringAfter("LaunchedEffect(listed.notice, listed.failure)").substringBefore("var refused")
    assertTrue(effect.contains("listed.notice == FORGET_FAILED"))
    assertTrue(effect.contains("listed.failure?.sentence == FORGET_FAILED"))
    assertTrue(effect.contains("checkAlerts()"))
  }

  @Test
  fun aNewIntentFromTheBackgroundIsTakenLikeTheFirstOne() {
    assertTrue(body(activity, "override fun onNewIntent").contains("take(intent)"))
  }

  @Test
  fun aFirstLaunchTakesItsIntent() {
    assertTrue(body(activity, "override fun onCreate").contains("if (savedInstanceState == null) take(intent)"))
  }

  @Test
  fun takeSendsTheActionThroughTheRoute() {
    assertTrue(
      body(activity, "private fun take").contains("incomingLink(intent.action, intent.data?.toString())")
    )
  }

  @Test
  fun aThreadLinkStacksItsRefsThroughTheTaskStack() {
    val thread = activity.substringAfter("is Landing.Thread ->").substringBefore("is Landing.Unshown")
    assertTrue(thread.contains("pages = to.stack()"))
  }

  @Test
  fun theNotificationBuildsItsIntentFromTheTap() {
    val open = body(notifier, "private fun open")
    assertTrue(open.contains("tapOf(spec)"))
    assertTrue(open.contains(".setAction(tap.action)"))
  }

  @Test
  fun theNeedsCardsControlsOfOtherModelsWaitLikeItsKeys() {
    assertTrue(squashed(body(activity, "private fun Choice(")).contains("{act{model.send()}}"))
    val old = squashed(body(activity, "private fun OldFiles("))
    assertTrue(old.contains("{act(model::ask)}"))
    assertTrue(old.contains("{act{model.delete(onDone)}}"))
    val call = squashed(activity.substringAfter("holder.SaveableStateProvider(\"fleet:\$open\")"))
    assertTrue(call.contains("act=fleet::act,"))
    assertTrue(call.contains("Choice(open.orEmpty(),ref,target,fleet::act)"))
    assertTrue(call.contains("oldFiles={OldFiles(open.orEmpty(),fleet::act,"))
    assertTrue(squashed(activity).contains("LaunchedEffect(fleet){fleet.appear()}"))
  }

  @Test
  fun theFleetClearsItsSettledAlertsFromThePhonesList() {
    assertTrue(body(activity, "private fun fleetModel(").contains("tray = Notifier.tray(applicationContext)"))
  }

  @Test
  fun theSkillsReadStartsInTheModelsScopeSoARotationCannotCancelIt() {
    val skills = body(activity, "private fun Skills(")
    assertTrue(skills.contains("model.reload()"))
    assertFalse(skills.contains("model.load()"))
  }

  @Test
  fun theSkillsSyncStartsInTheModelsScopeSoARotationCannotCancelIt() {
    val skills = body(activity, "private fun Skills(")
    assertTrue(skills.contains("model.sync(it.scope, it.project)"))
    assertFalse(skills.contains("runSync"))
  }

  @Test
  fun theFleetMenuOpensTheSkillsScreen() {
    assertTrue(activity.contains("onSkills = { skills = open }"))
  }

  @Test
  fun aReportOrAttemptOpenedFromTheBarWaitsBeforeMarkReadAndKeptActions() {
    val attempt = squashed(body(activity, "private fun Attempt("))
    assertTrue(attempt.contains("{report->owner.landed{model.markRead(report)}}"))
    assertTrue(attempt.contains("{owner.landed{model.armDiscard()}}"))
    assertTrue(attempt.contains("{owner.landed{model.keepChanges()}}"))
    assertTrue(attempt.contains("{discard->owner.landed{model.clean(discard)}}"))
    assertTrue(attempt.contains("{line->owner.landed{onAsk(line)}}"))
    val report = squashed(body(activity, "private fun Report("))
    assertTrue(report.contains("{owner.landed{model.markRead()}}"))
  }

  private fun squashed(text: String) = text.replace(Regex("\\s+"), "")

  @Test
  fun anUnshownPageShowsItsFleetAndNamesThePageInTheNotice() {
    val branch = activity.substringAfter("is Landing.Unshown ->").substringBefore("is Landing.Refused")
    assertTrue(branch.contains("show(to.fleet)"))
    assertTrue(branch.contains("refused = notShown(to.what)"))
  }

  @Test
  fun aRefusedLinkShowsTheCoresMessage() {
    val branch = activity.substringAfter("is Landing.Refused ->").lineSequence().first()
    assertTrue(branch.contains("refused = to.message"))
  }

  @Test
  fun theQueueNoticeCallbackSetsTheNotice() {
    val call = squashed(activity.substringAfter("holder.SaveableStateProvider(\"fleet:\$open\")").substringBefore("chat ="))
    assertTrue(call.contains("{pages=openPage(pages,refTarget(it))},{refused=it},{pages=openPage(pages,refTarget(it))}"))
  }

  @Test
  fun thePageDrawnIsTheLastOneOpenedAndKeepsItsOwnState() {
    assertTrue(activity.contains("val top = currentTask(pages)"))
    assertTrue(activity.contains("holder.SaveableStateProvider(\"page:\$open:\$top\")"))
    assertTrue(activity.contains("when (val page = pageTarget(top))"))
  }

  @Test
  fun askingTheSupervisorFromAPageAppendsToTheDraftAndOpensChat() {
    val ask = squashed(activity.substringAfter("val ask =").substringBefore("if (top != null)"))
    assertTrue(ask.contains("chatModel(id).append(line)reveal(id,Tab.Chat)"))
    for (page in listOf("Decision", "Report", "Attempt", "Task")) {
      val route = activity.substringAfter("is ThreadTarget.$page -> $page(").substringBefore("\n")
      assertTrue(page, route.contains(", ask"))
      val wired = squashed(body(activity, "private fun $page("))
      assertTrue(page, wired.contains("{owner.landed{onAsk(aboutLine(ref))}}"))
    }
  }

  @Test
  fun aWebLinkWithNoBrowserSaysSo() {
    val browse = activity.substringAfter("val browse =").substringBefore("\n        val ")
    assertTrue(squashed(browse).contains("catch(_:ActivityNotFoundException){refused=NO_LINK_APP}"))
  }

  @Test
  fun theNoticeIsDrawnFromTheRefusedState() {
    assertTrue(squashed(activity).contains("refused?.let{Refusal(it,tabs)}"))
  }

  @Test
  fun everyMarkdownLinkSpanAsksTheLinkTarget() {
    val markdown = File("$sources/MarkdownView.kt").readText()
    assertTrue(Regex("""link\(linkTarget\(span\),""").findAll(markdown).count() == 3)
    assertFalse(markdown.contains("ThreadTarget.Browser("))
    assertTrue(squashed(body(markdown, "internal fun linkTarget")).contains("isMdLink->externalTarget(span.url)"))
  }
}
