package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.ScreenOrientation
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val choices =
  listOf(
    ChoiceOption("1", "Pin 0.14.2", "reproducible builds; we bump it by hand", "1. Pin 0.14.2", recommended = true),
    ChoiceOption("2", "Track 0.14.x", "patch fixes arrive by themselves", "2. Track 0.14.x"),
    ChoiceOption("3", "Track the latest release", "newest features, and CI may break again", "3. Track the latest release"),
    ChoiceOption("4", "Other", "", "4. Other", other = true)
  )

private fun detailOf(status: String = "open", answer: String = "", by: String = "") =
  DecisionDetail(
    DecisionInfo(status, "Pin luvus to which version?", answer, by, "2026-11-11T11:40:00Z"),
    DecisionTask("t40", "Pin the luvus version in CI"),
    "CI broke when luvus 0.15 changed the output of its session list. Pick how CI follows luvus from now on.\n\n" +
      choices.joinToString("\n") { "${it.key}. ${it.label} - ${it.note}" },
    choices
  )

private val recommended = DecisionState(detailOf(), picked = "2")

private val other =
  DecisionState(detailOf(), picked = "4", note = "Pin to 0.14.x for CI only, and let the laptop follow the latest.")

private val withPictures =
  DecisionState(
    detailOf(),
    picked = "2",
    pictures = true,
    attached =
      listOf(
        Attached("20261121-101500-1-kitchen.jpg", "kitchen.jpg", "image", 2_400_000),
        Attached("20261121-101500-2-table.jpg", "table.jpg", "image", 1_800_000)
      ),
    uploading = listOf("window.jpg")
  )

private val pictureAttach = PictureAttach(AttachActions({}, {}, {}), {})

private val answered =
  DecisionState(
    detailOf("answered", "2. Track 0.14.x\nPatch fixes are enough for CI.", "phone (Pixel 8)"),
    message = "d12 is already answered."
  )

private val answeredApproval =
  DecisionState(
    detailOf("answered", "1. not yet", "phone (Pixel 8)").let {
      it.copy(decision = it.decision.copy(pr = DecisionPr("https://github.com/acme/app/pull/7", "1a2b3c4", "green", "1")))
    }
  )

private fun multiDetailOf(status: String = "open", answer: String = "", by: String = "") =
  detailOf(status, answer, by).let { it.copy(decision = it.decision.copy(multi = true)) }

private val multiOpen = DecisionState(multiDetailOf(), picks = listOf("2", "3"))

private val multiAnswered =
  DecisionState(
    multiDetailOf(
      "answered",
      "2. Track 0.14.x; 3. Track the latest release\nPatch fixes and a newer release.",
      "phone (Pixel 8)"
    ),
    message = "d12 is already answered."
  )

private val refunds =
  listOf(
    ChoiceOption("1", "Refund all 38 now", "31 cards go back today; for the 7 bank transfers you upload a file", "1. Refund all 38 now", recommended = true),
    ChoiceOption("2", "Cards now, bank transfers on Monday", "nothing to do for you today; 7 people wait 4 more days", "2. Cards now, bank transfers on Monday"),
    ChoiceOption("3", "Wait until people ask", "nothing goes out; the provider can open a dispute after 10 days", "3. Wait until people ask")
  )

private val question =
  DecisionState(
    DecisionDetail(
      DecisionInfo("open", "How do we pay back the 38 double-charged bookings?", createdAt = "2026-11-11T11:40:00Z"),
      DecisionTask("t209", "Stop the double charge at checkout"),
      "Last night between 02:10 and 02:55 the payment page charged 38 bookings twice.\n\n" +
        "The provider confirms 31 card payments and 7 bank transfers, EUR 2,914.60 in total. The page is fixed " +
        "and has a test now. Support has had four messages so far, all of them polite. Refunding the cards costs " +
        "no fee; the transfers cost EUR 412 if the bank treats them as urgent.\n\n" +
        "**A refund cannot be undone.** Whatever you choose, I do a dry run first and show you the list with " +
        "names and amounts.\n\n" +
        refunds.joinToString("\n") { "${it.key}. ${it.label} - ${it.note}" },
      refunds
    )
  )

private val needs =
  FleetState(
    name = "atlas",
    pill = Badge("blocked", Tone.Fail),
    waiting = 3,
    tone = Tone.Wait,
    loaded = true,
    tab = Tab.Needs,
    entries =
      entriesOf(
        listOf(
          Need("decision", "d12", "Pin luvus to which version?", "DECISION", "wait", "t40", createdAt = "2026-11-11T11:40:00Z"),
          Need("decision", "d11", "Keep the old cookie name readable for one release?", "DECISION", "wait", "t41", createdAt = "2026-11-11T10:05:00Z"),
          Need("report", "r91", "Cookie rename: done", "REPORT", "neutral", "t41", createdAt = "2026-11-11T11:48:00Z", report = "r91")
        )
      ),
    open = "decision:d12"
  )

class DecisionRouteTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi =
    Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2000), snapshotHandler = frames)

  @Test
  fun theTaskOfADecisionOpensOnATapOfFullHeight() {
    val opened = mutableListOf<ThreadTarget>()
    var small = emptyList<String>()
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      small = taps.undersized().filter { "t40" in it }
      taps.tap("for t40 Pin the luvus version in CI")
    }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        DecisionScreen("d12", recommended, {}, {}, {}, {}, {}, onTarget = { opened += it })
      }
    }
    assertEquals(listOf<ThreadTarget>(ThreadTarget.Task("t40")), opened)
    assertEquals(emptyList<String>(), small)
  }

  @Test
  fun theWarningStandsBeforeTheChoicesAndTheFoldSaysItsState() {
    val fold = "52 more words, EUR 2,914.60, EUR 412"
    val states = mutableListOf<String?>()
    var frame = 0
    var warningFirst = false
    var off = false
    var opened = false
    var small = emptyList<String>()
    lateinit var view: View
    frames.onFrame = {
      val taps = Taps(view)
      when (frame++) {
        1 -> {
          warningFirst = taps.visible("A refund cannot be undone.").bottom <= taps.visible("Refund all 38 now").top
          off = taps.disabled("Pick one")
          small = taps.undersized().filter { fold in it }
          states += taps.state(fold)
          taps.tap(fold)
        }
        4 -> {
          states += taps.state(fold)
          opened = taps.labels().any { it.startsWith("The provider confirms") }
        }
      }
    }
    paparazzi.gif(start = 0L, end = 600L, fps = 10) {
      HandTheme(false) {
        view = LocalView.current
        DecisionScreen("d12", question, {}, {}, {}, {}, {})
      }
    }
    assertEquals(listOf<String?>("Collapsed", "Expanded"), states)
    assertTrue(warningFirst)
    assertTrue(off)
    assertTrue(opened)
    assertEquals(emptyList<String>(), small)
  }
}

class DecisionScreenTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2000))

  private fun screen(dark: Boolean, state: DecisionState, pictures: PictureAttach? = null) =
    paparazzi.snapshot {
      HandTheme(dark) { DecisionScreen("d12", state, {}, {}, {}, {}, {}, pictures = pictures) }
    }

  private fun inPlace(dark: Boolean, state: DecisionState = recommended) =
    paparazzi.snapshot {
      HandTheme(dark) {
        FleetScreen("f000000000003", needs, {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, chat = {}) {
          ChoiceForm("d12", state, {}, {}, {}, {}) {}
        }
      }
    }

  @Test fun recommendedLight() = screen(false, recommended)

  @Test fun recommendedDark() = screen(true, recommended)

  @Test fun otherLight() = screen(false, other)

  @Test fun otherDark() = screen(true, other)

  @Test fun picturesLight() = screen(false, withPictures, pictureAttach)

  @Test fun picturesDark() = screen(true, withPictures, pictureAttach)

  @Test fun answeredLight() = screen(false, answered)

  @Test fun answeredDark() = screen(true, answered)

  @Test fun answeredApprovalLight() = screen(false, answeredApproval)

  @Test fun answeredApprovalDark() = screen(true, answeredApproval)

  @Test fun multiLight() = screen(false, multiOpen)

  @Test fun multiDark() = screen(true, multiOpen)

  @Test fun multiAnsweredLight() = screen(false, multiAnswered)

  @Test fun multiAnsweredDark() = screen(true, multiAnswered)

  @Test fun needsInPlaceLight() = inPlace(false)

  @Test fun needsInPlaceDark() = inPlace(true)

  @Test fun questionLight() = screen(false, question)

  @Test fun questionDark() = screen(true, question)

  @Test fun questionInNeedsLight() = inPlace(false, question)

  @Test
  fun questionLargestFontLight() {
    paparazzi.unsafeUpdateConfig(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 4600, fontScale = 2f))
    screen(false, question)
  }

  @Test
  fun questionLandscapeLight() {
    paparazzi.unsafeUpdateConfig(
      deviceConfig =
        DeviceConfig.PIXEL_5.copy(screenWidth = 2340, screenHeight = 1700, orientation = ScreenOrientation.LANDSCAPE)
    )
    screen(false, question)
  }
}
