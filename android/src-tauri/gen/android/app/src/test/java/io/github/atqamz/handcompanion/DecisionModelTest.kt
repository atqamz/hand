package io.github.atqamz.handcompanion

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val DECISION_FLEET = "f000000000003"

private val choices =
  """[{"key":"1","label":"Pin 0.14.2","note":"reproducible builds","value":"1. Pin 0.14.2","recommended":true},""" +
    """{"key":"2","label":"Track 0.14.x","note":"patch fixes arrive","value":"2. Track 0.14.x"},""" +
    """{"key":"3","label":"Other","value":"3. Other","other":true}]"""

private val body =
  "CI broke when luvus 0.15 changed its output.\\n\\n1. Pin 0.14.2 (recommended) - reproducible builds\\n" +
    "2. Track 0.14.x - patch fixes arrive\\n3. Other\\n\\n```\\n1. kept in the fence\\n```"

private fun detailOf(
  status: String = "open",
  answer: String = "",
  by: String = "",
  opts: String = choices,
  multi: Boolean = false
) =
  Raw(
    200,
    """{"version":1,"fleet":{"id":"$DECISION_FLEET","name":"atlas"},"data":{"decision":{"ref":"d12","task":"t40",""" +
      """"status":"$status","headline":"Pin luvus to which version?","question":"q","answer":"$answer",""" +
      """"answered_by":"$by","created_at":"2026-11-11T11:40:00Z","multi":$multi},""" +
      """"task":{"ref":"t40","title":"Pin the luvus version in CI"},"body":"$body","options":$opts}}"""
  )

private fun refusedAnswer(status: Int, code: String) =
  Raw(status, """{"error":{"code":"$code","message":"no"}}""")

private class Drafting : Drafts {
  val saved = mutableMapOf<String, String>()

  override fun read(fleet: String, ref: String) = saved["$fleet/$ref"].orEmpty()

  override fun write(fleet: String, ref: String, note: String) {
    if (note.isEmpty()) saved.remove("$fleet/$ref") else saved["$fleet/$ref"] = note
  }
}

private class DecisionBoard(var read: () -> Raw = { detailOf() }, var post: (String?) -> Raw = { detailOf("answered") }) :
  Transport {
  val calls = mutableListOf<String>()
  val bodies = mutableListOf<String?>()
  var sendingDuring: Boolean? = null
  var model: DecisionModel? = null

  override fun request(fleet: String, post: Boolean, path: String, csrf: String?, body: String?): Raw {
    calls += "${if (post) "POST" else "GET"} $path"
    return when {
      path == "/api/v1/session" ->
        Raw(200, """{"version":1,"fleet":{"id":"$DECISION_FLEET","name":"atlas"},"data":{"csrf":"tok"}}""")
      post -> {
        bodies += body
        sendingDuring = model?.state?.value?.sending
        this.post(body)
      }
      else -> read()
    }
  }
}

private fun modelOf(board: DecisionBoard, drafts: Drafts = Drafting()) =
  DecisionModel(DECISION_FLEET, "d12", board, drafts).also { board.model = it }

private fun DecisionModel.now() = state.value

private fun DecisionModel.loaded() = also { runBlocking { load() } }

private fun postsTo(board: DecisionBoard) = board.calls.count { it.startsWith("POST") }

class DecisionModelTest {
  @Test
  fun theOptionsComeFromTheApiAndTheQuestionLosesItsOptionLines() {
    val model = modelOf(DecisionBoard()).loaded()
    val detail = model.now().detail!!
    assertEquals(listOf("1", "2", "3"), detail.options.map { it.key })
    assertEquals("reproducible builds", detail.options[0].note)
    assertEquals(
      "CI broke when luvus 0.15 changed its output.\n\n\n```\n1. kept in the fence\n```",
      prose(detail.body, detail.options)
    )
  }

  @Test
  fun aNumberedLineInATildeFenceStaysInTheProse() {
    val body = "Pick\n\n~~~\n1. kept in the tilde fence\n~~~\n\n1. Keep - note\n2. Drop"
    val options =
      listOf(
        ChoiceOption("1", "1", value = "1. Keep"),
        ChoiceOption("2", "2", value = "2. Drop")
      )
    assertEquals("Pick\n\n~~~\n1. kept in the tilde fence\n~~~", prose(body, options))
  }

  @Test
  fun aBodyWithoutOptionsStaysWhole() {
    assertEquals("1. a\n2. b", prose("1. a\n2. b", emptyList()))
  }

  @Test
  fun onlyTheRecommendedOptionCarriesTheBadge() {
    val detail = modelOf(DecisionBoard()).loaded().now().detail!!
    assertEquals(listOf("1"), detail.options.filter { it.recommended }.map { it.key })
  }

  @Test
  fun sendingWithNothingPickedOrWrittenAsksForOne() {
    val board = DecisionBoard()
    val model = modelOf(board).loaded()
    runBlocking { model.answer() }
    assertEquals("Pick an option or write an answer.", model.now().message)
    assertEquals(0, postsTo(board))
  }

  @Test
  fun anOtherOptionNeedsANote() {
    val board = DecisionBoard()
    val model = modelOf(board).loaded()
    model.pick("3")
    runBlocking { model.answer() }
    assertEquals("Write your answer.", model.now().message)
    assertEquals(0, postsTo(board))
    model.edit("  keep it loose  ")
    runBlocking { model.answer() }
    assertEquals(1, postsTo(board))
    assertEquals("""{"choice":"3. Other","note":"keep it loose"}""", board.bodies.single())
  }

  @Test
  fun theWarningOfASentAnswerOutlivesItsNeedsCardAndAPageRebuild() {
    val answered = detailOf("answered", "yes").body.replaceFirst("{", """{"warn":"this answer approves no merge",""")
    val board = DecisionBoard(post = { Raw(200, answered) })
    val noNeeds =
      """{"version":1,"fleet":{"id":"$DECISION_FLEET","name":"atlas"},"cursor":"c","data":{"agent_state":"idle",""" +
        """"composer_hint":"","pill":"ok","line":"ok","gauge":{"text":"","level":"","pct":0},"compactions":0,""" +
        """"needs":{"waiting":0,"more":0,"worst_count":0,"items":[]},""" +
        """"tasks":{"active":0,"inbox":0,"done":0,"abandoned":0},"projects":1}}"""
    val fleet = FleetModel(DECISION_FLEET, null, { _, _, _, _, _ -> Raw(200, noNeeds) }, { null }, { "12:41" })
    val model = DecisionModel(DECISION_FLEET, "d12", board, Drafting(), onWarn = { fleet.warn("d12", it) }).loaded()
    model.edit("yes")
    runBlocking { model.answer() }
    board.read = { detailOf("answered", "yes") }
    model.loaded()
    runBlocking { fleet.refresh() }
    assertEquals("this answer approves no merge", model.now().message)
    assertTrue(fleet.state.value.loaded)
    assertEquals(mapOf("d12" to "this answer approves no merge"), fleet.state.value.warnings)
    fleet.closeWarning("d12")
    assertTrue(fleet.state.value.warnings.isEmpty())
  }

  @Test
  fun aWarningOnASentAnswerStaysOnTheScreen() {
    val answered = detailOf("answered", "yes").body.replaceFirst("{", """{"warn":"this answer approves no merge",""")
    val board = DecisionBoard(post = { Raw(200, answered) })
    val model = modelOf(board).loaded()
    model.edit("yes")
    runBlocking { model.answer() }
    assertTrue(model.now().answered)
    assertEquals("this answer approves no merge", model.now().message)
  }

  @Test
  fun aPickWithANoteSaysThatNothingIsApproved() {
    val warn = "this answer approves no merge, because a note is below the picked option"
    val answered = detailOf("answered", "1. Pin 0.14.2\\n\\nnot yet").body.replaceFirst("{", """{"warn":"$warn",""")
    val board = DecisionBoard(post = { Raw(200, answered) })
    val model = modelOf(board).loaded()
    model.pick("1")
    model.edit("not yet")
    runBlocking { model.answer() }
    assertEquals("""{"choice":"1. Pin 0.14.2","note":"not yet"}""", board.bodies.single())
    assertTrue(model.now().answered)
    assertEquals(warn, model.now().message)
  }

  @Test
  fun theSendButtonIsOffUntilThereIsAnAnswerAndNamesIt() {
    val options =
      listOf(
        ChoiceOption("1", "Pin", "", "1. Pin"),
        ChoiceOption("2", "Track", "", "2. Track"),
        ChoiceOption("3", "Other", "", "3. Other", other = true)
      )
    val open = DecisionState(DecisionDetail(DecisionInfo("open", "Which?"), DecisionTask("t1", "Pin"), "", options))
    val multi = open.copy(detail = open.detail!!.copy(decision = DecisionInfo("open", "Which?", multi = true)))
    val free = open.copy(detail = open.detail!!.copy(options = emptyList()))
    val photo = listOf(Attached("1-a.jpg", "a.jpg", "image", 1))
    listOf(
      open to "off Pick one",
      open.copy(note = "  ") to "off Pick one",
      open.copy(picked = "1") to "on Send: Pin",
      open.copy(picked = "1", sending = true) to "on Sending…",
      open.copy(picked = "3") to "off Write your answer",
      open.copy(picked = "3", note = "later") to "on Send your own answer",
      open.copy(note = "later") to "on Send your own answer",
      open.copy(pictures = true, attached = photo) to "on Send your own answer",
      open.copy(attached = photo) to "off Pick one",
      multi to "off Pick one or more",
      multi.copy(picks = listOf("2", "1")) to "on Send: Pin, Track",
      free to "off Write your answer",
      free.copy(note = "later") to "on Send answer"
    ).forEach { (state, want) ->
      assertEquals(want, (if (state.ready) "on " else "off ") + state.sendLabel)
    }
  }

  @Test
  fun aNoteAloneIsAnAnswer() {
    val board = DecisionBoard()
    val model = modelOf(board).loaded()
    model.edit("later")
    runBlocking { model.answer() }
    assertEquals("""{"choice":"","note":"later"}""", board.bodies.single())
  }

  @Test
  fun aSentAnswerSwapsTheFormForTheAnsweredState() {
    val board = DecisionBoard(post = { detailOf("answered", "2. Track 0.14.x\\nfine", "phone (Pixel)") })
    val model = modelOf(board).loaded()
    model.pick("2")
    runBlocking { model.answer() }
    val state = model.now()
    assertTrue(state.answered)
    assertFalse(state.sending)
    assertNull(state.message)
    assertEquals("""{"choice":"2. Track 0.14.x","note":""}""", board.bodies.single())
    val shown = state.detail!!
    assertEquals("2", chosenKey(shown.options, shown.decision.answer))
    assertEquals("fine", answerNote(shown.options, shown.decision.answer))
    assertTrue("POST /api/v1/decision/d12/answer" in board.calls)
  }

  @Test
  fun sendingStaysOffWhileTheAnswerIsInFlightAndASecondTapSendsNothing() {
    val board = DecisionBoard()
    board.post = {
      runBlocking { board.model!!.answer() }
      detailOf("answered")
    }
    val model = modelOf(board).loaded()
    model.pick("1")
    runBlocking { model.answer() }
    assertEquals(true, board.sendingDuring)
    assertEquals(1, postsTo(board))
  }

  @Test
  fun anAnsweredDecisionSendsNothing() {
    val board = DecisionBoard()
    val model = modelOf(board).loaded()
    model.pick("1")
    runBlocking { model.answer() }
    runBlocking { model.answer() }
    assertEquals(1, postsTo(board))
  }

  @Test
  fun anAnswerGivenElsewhereShowsTheAnsweredState() {
    val board = DecisionBoard(post = { refusedAnswer(409, "conflict") })
    val model = modelOf(board).loaded()
    model.pick("1")
    board.read = { detailOf("answered", "2. Track 0.14.x", "operator (desktop)") }
    runBlocking { model.answer() }
    val state = model.now()
    assertEquals("d12 is already answered.", state.message)
    assertTrue(state.answered)
    assertEquals("2", chosenKey(state.detail!!.options, state.detail!!.decision.answer))
  }

  @Test
  fun aWithdrawnDecisionSaysSoAfterTheReRead() {
    val board = DecisionBoard(post = { refusedAnswer(409, "conflict") })
    val model = modelOf(board).loaded()
    model.pick("1")
    board.read = { detailOf("withdrawn") }
    runBlocking { model.answer() }
    assertEquals("d12 is already withdrawn.", model.now().message)
    assertTrue(model.now().answered)
  }

  @Test
  fun aConflictWhoseReReadFailsKeepsTheFormAndNeverGuessesTheStatus() {
    val board = DecisionBoard(post = { refusedAnswer(409, "conflict") })
    val model = modelOf(board).loaded()
    model.pick("1")
    board.read = { throw BoardError.Unreachable }
    runBlocking { model.answer() }
    assertEquals("d12 is no longer open.", model.now().message)
    assertFalse(model.now().answered)
  }

  @Test
  fun aLostAnswerReadsTheDecisionAgainAndAnAnsweredOneDropsTheWarning() {
    val board = DecisionBoard(post = { throw BoardError.Lost })
    val model = modelOf(board).loaded()
    model.pick("1")
    board.read = { detailOf("answered", "1. Pin 0.14.2") }
    runBlocking { model.answer() }
    val state = model.now()
    assertNull(state.message)
    assertTrue(state.answered)
    assertEquals(2, board.calls.count { it == "GET /api/v1/decision/d12" })
  }

  @Test
  fun aTimedOutAnswerThatDidNotLandKeepsTheFormAndTheNote() {
    val drafts = Drafting()
    val board = DecisionBoard(post = { throw BoardError.TimedOut })
    val model = modelOf(board, drafts).loaded()
    model.pick("1")
    model.edit("why")
    runBlocking { model.answer() }
    val state = model.now()
    assertFalse(state.answered)
    assertFalse(state.sending)
    assertEquals("Not sure d12 was sent. The answer may have been sent.", state.message)
    assertEquals("why", state.note)
    assertEquals("why", drafts.read(DECISION_FLEET, "d12"))
  }

  @Test
  fun aTwoHundredThatCannotBeReadClearsTheDraftAndReadsTheDecisionAgain() {
    val drafts = Drafting()
    val board = DecisionBoard(post = { Raw(200, "{}") })
    val model = modelOf(board, drafts).loaded()
    model.pick("1")
    model.edit("why")
    board.read = { detailOf("answered", "1. Pin 0.14.2\\nwhy") }
    runBlocking { model.answer() }
    assertEquals("", drafts.read(DECISION_FLEET, "d12"))
    assertEquals("", model.now().note)
    assertTrue(model.now().answered)
    assertEquals(2, board.calls.count { it == "GET /api/v1/decision/d12" })
  }

  @Test
  fun readingAClosedDecisionDropsItsDraftAndWarning() {
    val drafts = Drafting()
    drafts.write(DECISION_FLEET, "d12", "late thought")
    val model = modelOf(DecisionBoard(read = { detailOf("answered", "2. Track 0.14.x") }), drafts).loaded()
    assertEquals("", drafts.read(DECISION_FLEET, "d12"))
    assertEquals("", model.now().note)
    assertNull(model.now().message)
  }

  @Test
  fun aRefusedAnswerKeepsTheFormAndSaysSo() {
    val board = DecisionBoard(post = { refusedAnswer(400, "bad_request") })
    val model = modelOf(board).loaded()
    model.pick("1")
    runBlocking { model.answer() }
    assertEquals("Could not send d12.", model.now().message)
    assertFalse(model.now().answered)
  }

  @Test
  fun aPhoneThatIsNoLongerPairedSaysSo() {
    val model = modelOf(DecisionBoard(read = { throw BoardError.Unpaired })).loaded()
    assertTrue(model.now().unpaired)
  }

  @Test
  fun aFailedReadShowsNoFormUntilRetried() {
    val board = DecisionBoard(read = { throw BoardError.Unreachable })
    val model = modelOf(board).loaded()
    assertTrue(model.now().failed)
    assertNull(model.now().detail)
    board.read = { detailOf() }
    model.loaded()
    assertFalse(model.now().failed)
    assertEquals(3, model.now().detail!!.options.size)
  }

  @Test
  fun theNoteIsKeptPerDecisionAndClearedAfterASuccessfulSend() {
    val drafts = Drafting()
    val first = modelOf(DecisionBoard(), drafts)
    first.edit("half a thought")
    assertEquals("half a thought", drafts.read(DECISION_FLEET, "d12"))
    assertEquals("", drafts.read(DECISION_FLEET, "d13"))
    val again = modelOf(DecisionBoard(), drafts).loaded()
    assertEquals("half a thought", again.now().note)
    again.pick("1")
    runBlocking { again.answer() }
    assertEquals("", drafts.read(DECISION_FLEET, "d12"))
    assertEquals("", again.now().note)
  }

  @Test
  fun aMultiDecisionTogglesSeveralOptionsAndSendsChoices() {
    val board =
      DecisionBoard(
        read = { detailOf(multi = true) },
        post = { detailOf("answered", "1. Pin 0.14.2; 2. Track 0.14.x\\n\\nboth stay", "phone (Pixel)", multi = true) }
      )
    val model = modelOf(board).loaded()
    assertTrue(model.now().detail!!.decision.multi)
    model.pick("1")
    model.pick("2")
    model.pick("2")
    model.pick("2")
    assertEquals(listOf("1", "2"), model.now().picks)
    runBlocking { model.answer() }
    assertEquals("""{"choices":["1. Pin 0.14.2","2. Track 0.14.x"],"note":""}""", board.bodies.single())
    assertTrue(model.now().answered)
    val shown = model.now().detail!!
    assertEquals(listOf("1", "2"), chosenKeys(shown.options, shown.decision.answer, true))
    assertEquals("both stay", answerNote(shown.options, shown.decision.answer))
  }

  @Test
  fun anOptionLabelWithASemicolonKeepsItsOwnKey() {
    val opts =
      """[{"key":"1","label":"A; 2. B","value":"1. A; 2. B"},{"key":"2","label":"B","value":"2. B"}]"""
    val single = modelOf(DecisionBoard(read = { detailOf(status = "answered", answer = "1. A; 2. B", opts = opts) })).loaded()
    val singleDetail = single.now().detail!!
    assertEquals("1", chosenKey(singleDetail.options, singleDetail.decision.answer))
    val multi = modelOf(DecisionBoard(read = { detailOf(status = "answered", answer = "1. A; 2. B", opts = opts, multi = true) })).loaded()
    val multiDetail = multi.now().detail!!
    assertEquals(listOf("1"), chosenKeys(multiDetail.options, multiDetail.decision.answer, true))
    val both =
      multiDetail.copy(
        decision = multiDetail.decision.copy(answer = "1. A; 2. B; 2. B"),
        options = listOf(multiDetail.options[0], multiDetail.options[1]),
      )
    assertEquals(listOf("1", "2"), chosenKeys(both.options, both.decision.answer, true))
  }

  @Test
  fun aMultiOtherNeedsANote() {
    val board = DecisionBoard(read = { detailOf(multi = true) })
    val model = modelOf(board).loaded()
    model.pick("1")
    model.pick("3")
    runBlocking { model.answer() }
    assertEquals("Write your answer.", model.now().message)
    assertEquals(0, postsTo(board))
    model.edit("keep it loose")
    runBlocking { model.answer() }
    assertEquals("""{"choices":["1. Pin 0.14.2","3. Other"],"note":"keep it loose"}""", board.bodies.single())
  }

  @Test
  fun aMultiDecisionNeedsAChoiceOrANote() {
    val board = DecisionBoard(read = { detailOf(multi = true) })
    val model = modelOf(board).loaded()
    runBlocking { model.answer() }
    assertEquals("Pick an option or write an answer.", model.now().message)
    assertEquals(0, postsTo(board))
    model.edit("later")
    runBlocking { model.answer() }
    assertEquals("""{"choices":[],"note":"later"}""", board.bodies.single())
  }

  @Test
  fun aNoteWithoutOptionsIsTheAnswer() {
    val board = DecisionBoard(read = { detailOf(opts = "[]") })
    val model = modelOf(board).loaded()
    runBlocking { model.answer() }
    assertEquals("Write your answer.", model.now().message)
    model.edit("yes")
    runBlocking { model.answer() }
    assertEquals("""{"choice":"","note":"yes"}""", board.bodies.single())
  }

  @Test
  fun aMergeApprovalMarksOnlyTheOptionsOwnLineAsTheAnswer() {
    val options = listOf(ChoiceOption("1", "Merge", value = "1. Merge"), ChoiceOption("2", "Hold", value = "2. Hold"))
    val pr = DecisionPr("https://github.com/acme/app/pull/7", "1a2b3c4", "green", "1")
    for (answer in listOf("1. Merge", " 1. Merge \r\n\r\n", "1. Merge\n\n[image 1: /fleet/inbox/shot.png]")) {
      assertEquals(answer, listOf("1"), chosenKeys(options, answer, pr = pr))
    }
    val noted = pr.copy(noteBelow = true)
    val withNote = "1. Merge\n\nnot yet"
    assertEquals(emptyList<String>(), chosenKeys(options, withNote, pr = noted))
    assertEquals(withNote, answerNote(options, withNote, noted))
    assertTrue(boardJson.decodeFromString<DecisionPr>("""{"url":"u","commit":"c","checks":"green","note_below":true}""").noteBelow)
    for (answer in listOf("1. not yet", "1) not yet", "1.\nnot yet", "1) Merge", "1. Merge it", "1. Merge\rnot yet")) {
      assertEquals(answer, emptyList<String>(), chosenKeys(options, answer, pr = pr))
      assertEquals(answer, answerNote(options, answer, pr))
    }
    assertEquals(listOf("1"), chosenKeys(options, "1. not yet"))
  }

  @Test
  fun aTappedOptionSendsItsValueUnchanged() {
    val value = "1. **Merge** #7\u00a0\u2013 land\u202fit 'now' (all)\u00a0"
    val opts = """[{"key":"1","label":"Merge","value":"$value"}]"""
    val board = DecisionBoard(read = { detailOf(opts = opts) })
    val model = modelOf(board).loaded()
    model.pick("1")
    runBlocking { model.answer() }
    assertEquals(value, boardJson.parseToJsonElement(board.bodies.single()!!).jsonObject["choice"]!!.jsonPrimitive.content)
  }
}

class DecisionMergeApprovalTest {
  private fun decoded(pr: String) =
    boardJson.decodeFromString(
      DecisionInfo.serializer(),
      """{"status":"open","headline":"Merge #7?","created_at":"2026-11-11T11:40:00Z","unknown":1$pr}"""
    )

  @Test
  fun anOlderBoardAnswerHasNoApproval() {
    assertNull(decoded("").pr)
  }

  @Test
  fun theCommitAndTheCheckStateAreRead() {
    val pr =
      decoded(""","pr":{"url":"https://github.com/acme/app/pull/7","commit":"1a2b3c4","checks":"red","approve":"1","override":true}""")
        .pr!!
    assertEquals("1a2b3c4", pr.commit)
    assertEquals("checks red", checksText(pr.checks))
    assertEquals(Tone.Fail, checksTone(pr.checks))
    assertTrue(pr.override)
  }

  @Test
  fun everyCheckStateHasAWordAndATone() {
    assertEquals(listOf(Tone.Pass, Tone.Wait, Tone.Fail, Tone.Neutral), listOf("green", "running", "red", "none").map(::checksTone))
    assertEquals("no checks reported", checksText("none"))
  }
}
