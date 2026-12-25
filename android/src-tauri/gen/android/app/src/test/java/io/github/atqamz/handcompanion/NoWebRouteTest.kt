package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f0123456789ab"
private val VECTORS = Json.parseToJsonElement(File("../../../../../docs/companion-vectors.json").readText()).jsonObject
private val SOURCES = File("src/main/java/io/github/atqamz/handcompanion")

private fun JsonObject.text(key: String) = getValue(key).jsonPrimitive.content

private fun JsonObject.list(key: String): JsonArray = getValue(key).jsonArray

private fun native(landing: Landing) =
  landing is Landing.Fleet || landing is Landing.Decision || landing is Landing.Thread

private fun alertLink(kind: String) =
  "handboard://open/$FLEET/" +
    when {
      kind == "decision.asked" -> "decision/d3"
      kind.startsWith("attempt.") -> "attempt/a7"
      else -> ""
    }

private fun answering(path: String) = { _: String -> """{"path":"$path"}""" }

class OpenVectorRouteTest {
  @Test
  fun everyValidOpenVectorLandsOnItsNativeScreen() {
    val valid = VECTORS.getValue("open").jsonObject.list("valid")
    assertTrue(valid.size >= 6)
    for (item in valid) {
      val vector = item.jsonObject
      val parsed = vector.getValue("parsed").jsonObject
      val page = parsed.text("page")
      val report = parsed["report"]?.jsonPrimitive?.content?.takeIf { it != "null" }
      val landed = landing(vector.text("link"), answering(parsed.text("path")))
      val want =
        when {
          page.isEmpty() -> Landing.Fleet(FLEET)
          page.startsWith("decision/") -> Landing.Decision(FLEET, page.removePrefix("decision/"))
          else -> Landing.Thread(FLEET, listOf(page.substringAfter('/')) + listOfNotNull(report))
        }
      assertEquals(vector.text("name"), want, landed)
      assertTrue(vector.text("name"), native(landed))
    }
  }

  @Test
  fun everyInvalidOpenVectorIsRefusedAndNeverOpensAPage() {
    val invalid = VECTORS.getValue("open").jsonObject.list("invalid")
    assertTrue(invalid.size >= 60)
    for (item in invalid) {
      val link = item.jsonObject.text("link")
      if (link.substringBefore('#') == "handboard://c") continue
      assertTrue(link, landing(link) { """{"message":"no"}""" } is Landing.Refused)
    }
  }

  @Test
  fun aPageWithNoNativeScreenSaysThisAppDoesNotShowItAndNamesIt() {
    val pages = listOf("connect", "screen", "tasks", "history", "alerts", "doc/reports/t3/notes.md", "future/x9")
    for (page in pages) {
      val landed = landing("handboard://open/$FLEET/$page", answering("/$FLEET/$page"))
      assertEquals(page, Landing.Unshown(FLEET, "the page \"$page\""), landed)
      assertFalse(page, native(landed))
      val sentence = notShown((landed as Landing.Unshown).what)
      assertTrue(sentence, sentence.startsWith("This app does not show "))
      assertTrue(sentence, page in sentence)
    }
  }

  @Test
  fun aLinkTheCoreRefusesForAPageThisAppDoesNotShowNamesThePage() {
    val refused = "This is not a link Hand can open."
    for (page in listOf("connect", "screen/a3", "history", "alerts", "pair", "report/r1", "doc/a/b.md", "future-x9")) {
      val landed = landing("handboard://open/$FLEET/$page") { """{"message":"$refused"}""" }
      val want = notShown("the page \"${page.substringBefore('/')}\"")
      assertEquals(page, Landing.Refused(want), landed)
    }
  }

  @Test
  fun aMalformedOrUnpairedLinkKeepsTheCoresSentence() {
    val refused = "This is not a link Hand can open."
    val unpaired = "Pair this Companion with your host first."
    val malformed =
      listOf(
        "handboard://open/$FLEET//task/t3",
        "handboard://open/$FLEET/Task/t3",
        "handboard://open/$FLEET/%74ask/t3",
        "handboard://open/$FLEET/../task/t3",
        "handboard://open/$FLEET/?x=1",
        "handboard://open/$FLEET/task/t0",
        "handboard://open/$FLEET/connect\n",
        "handboard://open/f0123456789a/connect"
      )
    for (link in malformed) assertEquals(link, Landing.Refused(refused), landing(link) { """{"message":"$refused"}""" })
    assertEquals(
      Landing.Refused(unpaired),
      landing("handboard://open/$FLEET/connect") { """{"message":"$unpaired"}""" }
    )
  }

  @Test
  fun aPageWithAReportAnchorStillNamesOnlyThePage() {
    val landed = landing("x", answering("/$FLEET/connect#r5"))
    assertEquals(Landing.Unshown(FLEET, "the page \"connect\""), landed)
  }
}

class AlertRouteTest {
  private val kinds = VECTORS.getValue("alerts").jsonObject.list("kinds").map { it.jsonPrimitive.content }

  private fun tap(kind: String, link: String?) =
    tapOf(alertSpec(FLEET, "hand", kind, "x1", "text", link)).let { incomingLink(it.action, it.uri) }

  @Test
  fun everyAlertKindTheFeedCanCarryLandsOnANativeScreen() {
    assertEquals(11, kinds.size)
    for (kind in kinds) {
      val link = alertLink(kind)
      val taken = tap(kind, link)
      assertEquals(kind, link, taken)
      val landed = landing(taken.orEmpty(), answering("/" + link.removePrefix("handboard://open/")))
      assertTrue("$kind $landed", native(landed))
    }
  }

  @Test
  fun everyAlertTheVectorsCarryLandsOnANativeScreen() {
    val exchanges = VECTORS.getValue("alerts").jsonObject.list("exchanges")
    var seen = 0
    for (exchange in exchanges) {
      val given = exchange.jsonObject["given"] as? JsonArray ?: continue
      for (alert in given) {
        val link = alert.jsonObject["link"]?.jsonPrimitive?.content ?: continue
        if (link.isEmpty()) continue
        seen++
        val landed = landing(link, answering("/" + link.removePrefix("handboard://open/")))
        assertTrue(link, native(landed))
      }
    }
    assertTrue(seen > 0)
  }

  @Test
  fun anAlertWithNoLinkOpensNoScreenAndNeverAWebPage() {
    for (kind in kinds) {
      assertNull(kind, tap(kind, null))
      assertNull(kind, tap(kind, ""))
      assertNull(kind, tap(kind, "https://example.test/$FLEET/task/t3"))
    }
    assertNull(incomingLink(tapOf(unpairedSpec(FLEET, "hand")).action, tapOf(unpairedSpec(FLEET, "hand")).uri))
    assertEquals(Landing.Phone, landing(incomingLink(tapOf(null).action, tapOf(null).uri).orEmpty()) { null })
  }
}

class DeliveredRouteTest {
  @Test
  fun everyDeliveredKindIsADocAnExternalLinkOrNothing() {
    val cases =
      listOf(
        TaskDeliverable("a.md", "file", "/doc/a.md") to ThreadTarget.Doc("a.md"),
        TaskDeliverable("d", "file", "/doc/reports/t1/") to ThreadTarget.Doc("reports/t1"),
        TaskDeliverable("a.md", "file") to ThreadTarget.None,
        TaskDeliverable("https://github.com/o/r/pull/1", "PR") to ThreadTarget.Browser("https://github.com/o/r/pull/1"),
        TaskDeliverable("https://example.test/x", "link") to ThreadTarget.Browser("https://example.test/x"),
        TaskDeliverable("mailto:a@example.test", "link") to ThreadTarget.Browser("mailto:a@example.test"),
        TaskDeliverable("", "PR") to ThreadTarget.None,
        TaskDeliverable("r5", "report") to ThreadTarget.None
      )
    for ((deliverable, want) in cases) assertEquals(deliverable.toString(), want, deliverableTarget(deliverable))
  }

  @Test
  fun aBoardAddressNeverGoesToTheBrowser() {
    val urls =
      listOf(
        "http://localhost:50123/$FLEET/task/t3",
        "http://LOCALHOST/$FLEET/",
        "http://127.0.0.1:8080/$FLEET/doc/a.md",
        "http://127.1.2.3/",
        "http://[::1]:8080/$FLEET/",
        "http://[0:0:0:0:0:0:0:1]/$FLEET/",
        "http://[::ffff:127.0.0.1]/",
        "http://[::]/",
        "file:///etc/passwd",
        "javascript:alert(1)",
        "handboard://open/$FLEET/task/t3",
        "/$FLEET/task/t3",
        "not a url"
      )
    for (url in urls) {
      assertEquals(url, ThreadTarget.None, externalTarget(url))
      assertEquals(url, ThreadTarget.None, deliverableTarget(TaskDeliverable(url, "link")))
    }
    assertEquals(ThreadTarget.Browser("https://example.test/a"), externalTarget("https://example.test/a"))
  }
}

class QueueRouteTest {
  private fun need(kind: String, ref: String? = "x1", keys: Boolean = false) =
    Need(kind, ref, "title", kind.uppercase(), "neutral", keys = if (keys) NeedKeys(emptyList(), 1, "d", 1) else null)

  private fun opensOf(need: Need) = entriesOf(listOf(need)).single().opens

  @Test
  fun everyQueueKindOpensANativeScreenAndOnlyAFutureKindTheNotice() {
    val native = setOf(Opens.Card, Opens.Choice, Opens.Row, Opens.Report)
    val kinds =
      listOf("blocked", "worker", "decision", "failure", "report", "limited", "resume", "stalled", "nosup", "quiet", "long", "kept", "artifacts")
    for (kind in kinds) {
      val opens = opensOf(need(kind))
      assertTrue("$kind $opens", opens in native)
    }
    assertEquals(Opens.Unshown, opensOf(need("a-future-kind")))
    assertEquals(Opens.Row, opensOf(need("worker")))
  }

  @Test
  fun theNoticeNamesTheItemThatWasTapped() {
    assertEquals(
      "This app does not show the limited item s2.",
      notShown(entriesOf(listOf(need("limited", "s2"))).single().unshown())
    )
    assertEquals(
      "This app does not show the a-future-kind item.",
      notShown(entriesOf(listOf(need("a-future-kind", null))).single().unshown())
    )
  }
}

class MenuRouteTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2200), snapshotHandler = frames)

  private fun labels(content: @androidx.compose.runtime.Composable () -> Unit): List<String> {
    var found = emptyList<String>()
    lateinit var view: View
    frames.onFrame = { found = Taps(view).labels() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        content()
      }
    }
    return found
  }

  @Test
  fun theFleetMenuHoldsAlertsAndSkillsAndNoWebBoard() {
    assertEquals(listOf("Alerts", "Skills"), fleetMenu({}, {}).map { it.first })
  }

  @Test
  fun taskReportAndAttemptScreensHaveNoMenuLeftToOpenTheWeb() {
    val shown =
      listOf(
        labels { TaskScreen(FLEET, "t3", TaskState(), {}, {}, {}, {}) },
        labels { ReportScreen(FLEET, "r5", ReportState(), {}, {}, {}, {}) },
        labels { AttemptScreen(FLEET, "a7", AttemptState(), {}, {}, {}, {}, {}) }
      )
    for (names in shown) {
      assertTrue("Back" in names)
      assertFalse(names.toString(), "Menu" in names)
      assertTrue(names.toString(), names.none { "web" in it.lowercase() })
    }
  }
}

class NoWebSourceTest {
  private val files = SOURCES.listFiles { file -> file.extension == "kt" }.orEmpty().sortedBy { it.name }

  @Test
  fun noScreenOrRouteReachesTheWebFallback() {
    assertTrue(files.size > 50)
    val banned =
      listOf("WebBoard(", "FallbackScreen(", "openBoard(", "Landing.Web", "Opens.Web", "ThreadTarget.Web", "onWeb", "web = ", "Core.fallback(")
    for (file in files) {
      val text = file.readText()
      for (word in banned) {
        assertFalse("${file.name} holds $word", word in text)
      }
    }
  }

  @Test
  fun noMainSourceHoldsAnHttpClientOrASocket() {
    for (file in files) {
      val text = file.readText()
      assertFalse("${file.name} HttpURLConnection", "HttpURLConnection" in text)
      assertFalse("${file.name} openConnection", "openConnection(" in text)
      assertFalse("${file.name} ServerSocket", "ServerSocket" in text)
      assertFalse("${file.name} Socket", "java.net.Socket" in text)
    }
  }

  @Test
  fun noMenuItemOrButtonOpensTheWebBoard() {
    for (file in files) {
      val text = file.readText()
      assertFalse("${file.name} Open web Board", "Open web Board" in text)
      assertFalse("${file.name} web Board has it", "The web Board has it" in text)
    }
  }

  private fun lines(file: File, vararg words: String) =
    file.readLines().count { line -> words.any { it in line } }

  @Test
  fun aBrowserIntentHasOneCallSiteAndItIsFedByTheExternalTarget() {
    val views = arrayOf("ACTION_VIEW", "intent.action.VIEW", "\"VIEW\"")
    val holders = files.filter { lines(it, *views) > 0 }
    assertEquals(listOf("AlertNotice.kt", "HandActivity.kt"), holders.map { it.name })
    val activity = File(SOURCES, "HandActivity.kt")
    assertEquals(2, lines(activity, *views))
    val code = activity.readText()
    val opener = code.substringAfter("val browse = { url: String ->").substringBefore("val sharing")
    assertTrue(opener, "Intent.ACTION_VIEW, Uri.parse(url)" in opener)
    val openWith = code.substringAfter("val openWith: () -> Unit =").substringBefore("val shareFile")
    assertTrue(openWith, "Intent(Intent.ACTION_VIEW)" in openWith)
    assertTrue(openWith, "FileProvider.getUriForFile" in openWith)
    assertTrue(openWith, ".setDataAndType(uri, mime)" in openWith)
    assertFalse(openWith, "Uri.parse(" in openWith)
    val feeds = code.lines().filter { Regex("""\bbrowse\b""").containsMatchIn(it) && "val browse" !in it }.map { it.trim() }
    assertEquals(listOf("browse", "if (to is ThreadTarget.Browser) browse(to.url) else pages = openPage(pages, to)"), feeds)
    val screen = File(SOURCES, "ThisPhoneScreen.kt").readText()
    assertEquals(listOf("onLink(releasePage(version))"), Regex("""onLink\([^\n]*?\)\)""").findAll(screen).map { it.value }.toList())
    val notice = File(SOURCES, "AlertNotice.kt")
    assertEquals(1, lines(notice, *views))
    assertTrue(notice.readText().contains("OPEN_PREFIX = \"handboard://open/\""))
    val browser = Regex("""(?<!is )ThreadTarget\.Browser\(""")
    val builders = files.filter { browser.containsMatchIn(it.readText()) }
    assertEquals(listOf("ExternalTarget.kt"), builders.map { it.name })
  }

  @Test
  fun aWebViewIsBuiltOnlyForTheDocPreview() {
    val allowed = mapOf("DocHtml.kt" to 1)
    val construction = Regex("""\bWebView\(""")
    for (file in files) {
      assertEquals(file.name, allowed[file.name] ?: 0, construction.findAll(file.readText()).count())
    }
  }

  @Test
  fun noSourceLoadsAnAddressIntoAWebView() {
    for (file in files) {
      val text = file.readText()
      assertFalse("${file.name} loadUrl", "loadUrl(" in text)
      assertFalse("${file.name} loadData", "loadData(" in text)
      assertFalse("${file.name} postUrl", "postUrl(" in text)
      if (file.name != "DocHtml.kt") assertFalse("${file.name} loadDataWithBaseURL", "loadDataWithBaseURL(" in text)
    }
  }

  @Test
  fun noSourceReachesTheFallbackByReflectionOrByName() {
    val names = listOf("FallbackScreen", "WebBoard", "FallbackKt", "Fallback.kt", "BoardBody", "navigation(", "CookieJar")
    val words = Regex("""\b(OPEN_FAILED|COOKIE_REFUSED|BOARD_TIMED_OUT|OPEN_MILLIS)\b""")
    for (file in files) {
      val text = file.readText()
      assertFalse("${file.name} Class.forName", "Class.forName" in text)
      assertFalse("${file.name} loadClass", "loadClass(" in text)
      for (name in names) assertFalse("${file.name} holds $name", name in text)
      assertFalse("${file.name} holds a fallback constant", words.containsMatchIn(text))
    }
  }
}
