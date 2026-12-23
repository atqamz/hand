package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import android.graphics.Color
import android.view.View
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot as State
import androidx.compose.ui.InternalComposeUiApi
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.text.LinkAnnotation
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.io.ByteArrayOutputStream
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test

private const val FLEET = "f00000000d0c5"
private const val PAGE = "reports/t1/audit.md"

private fun png(width: Int = 400, height: Int = 240): ByteArray {
  val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
  bitmap.eraseColor(Color.rgb(36, 78, 126))
  val out = ByteArrayOutputStream()
  bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
  return out.toByteArray()
}

private class Shelf(private val files: Set<String>, private val denied: Set<String> = emptySet()) : FileSource {
  val asked = CopyOnWriteArrayList<String>()

  override fun file(fleet: String, path: String): ByteArray {
    asked += path
    val name = path.removePrefix("/api/v1/doc/").removeSuffix("?raw")
    if (name in denied) throw FileFailed(BoardError.Forbidden("hidden", null))
    if (name !in files) throw FileFailed(BoardError.NotFound("no such file", null))
    return png()
  }
}

private fun board(source: String) =
  Transport { _, _, path, _, _ ->
    if (path.endsWith("?raw")) Raw(200, source)
    else
      Raw(
        200,
        """{"version":1,"fleet":{"id":"$FLEET","name":"atlas"},""" +
          """"data":{"path":"$PAGE","name":"audit.md","kind":"markdown","text":true,"size":303}}"""
      )
  }

private class Queued : CoroutineDispatcher() {
  private val waiting = ArrayDeque<Runnable>()

  override fun dispatch(context: CoroutineContext, block: Runnable) {
    waiting.addLast(block)
  }

  fun release() {
    while (waiting.isNotEmpty()) waiting.removeFirst().run()
  }
}

@OptIn(InternalComposeUiApi::class)
private fun nodes(view: View): List<SemanticsNode> {
  fun walk(node: SemanticsNode): List<SemanticsNode> = listOf(node) + node.children.flatMap(::walk)
  return walk((view as ViewRootForTest).semanticsOwner.rootSemanticsNode)
}

private fun follow(view: View, words: String) {
  val text =
    nodes(view)
      .flatMap { it.config.getOrNull(SemanticsProperties.Text).orEmpty() }
      .first { words in it.text }
  val link =
    text.getLinkAnnotations(0, text.length)
      .first { text.text.substring(it.start, it.end) == words }
      .item as LinkAnnotation.Clickable
  checkNotNull(link.linkInteractionListener).onClick(link)
}

private fun scroll(view: View, pixels: Float) {
  val list = nodes(view).first { SemanticsProperties.VerticalScrollAxisRange in it.config }
  checkNotNull(list.config[SemanticsActions.ScrollBy].action).invoke(0f, pixels)
}

private fun firstLine(view: View): Pair<String, Float> {
  val name = Taps(view).labels().first { it.startsWith("line ") }
  return name to Taps(view).rect(name).top
}

private fun filler(count: Int) = (1..count).joinToString("") { "line $it\n\n" }

@OptIn(ExperimentalCoroutinesApi::class)
class DocPicturesTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  @Before fun main() = Dispatchers.setMain(Dispatchers.Unconfined)

  @After fun reset() = Dispatchers.resetMain()

  private fun read(source: String): DocState = runBlocking {
    val model = DocModel(FLEET, PAGE, board(source), files = FileSource { _, _ -> null })
    model.load()
    model.state.value
  }

  private fun play(
    state: DocState,
    loader: AttachmentLoader,
    onTarget: (ThreadTarget) -> Unit = {},
    away: () -> Boolean = { false },
    steps: Map<Int, (View) -> Unit>
  ) {
    var frame = 0
    lateinit var view: View
    frames.onFrame = {
      steps[++frame]?.invoke(view)
      State.sendApplyNotifications()
    }
    val last = steps.keys.max()
    paparazzi.gif(start = 0L, end = (last + 2) * 100L, fps = 10) {
      view = LocalView.current
      val holder = rememberSaveableStateHolder()
      CompositionLocalProvider(LocalAttachments provides loader) {
        HandTheme(false) {
          if (away()) Text("elsewhere")
          else holder.SaveableStateProvider("doc") { DocScreen(FLEET, PAGE, state, {}, {}, {}, {}, onTarget) }
        }
      }
    }
    assertTrue("frames", frame >= last)
  }

  private fun open(source: String, shelf: Shelf, onTarget: (ThreadTarget) -> Unit = {}, then: (View) -> Unit) =
    play(read(source), AttachmentLoader(shelf, Dispatchers.Unconfined), onTarget, steps = mapOf(6 to then))

  private fun labels(view: View) = Taps(view).labels()

  @Test
  fun aPictureBesideTheFileIsDrawnWithItsTextAndOpensLarge() {
    val shelf = Shelf(setOf("reports/t1/shots/a.png"))
    val opened = mutableListOf<ThreadTarget>()
    open("# Audit\n\n![the export chart](shots/a.png)\n", shelf, opened::add) {
      assertTrue(labels(it).toString(), "the export chart" in labels(it))
      Taps(it).tap("the export chart")
    }
    assertEquals(listOf("/api/v1/doc/reports/t1/shots/a.png?raw"), shelf.asked.toList())
    assertEquals(listOf<ThreadTarget>(ThreadTarget.Doc("reports/t1/shots/a.png")), opened)
  }

  @Test
  fun aPictureThatIsNotBesideTheFileIsReadFromTheFleetFolderAndARefusalEndsTheSearch() {
    val shelf = Shelf(setOf("shots/fleet.png", "shots/hidden.png"), setOf("reports/t1/shots/hidden.png"))
    val opened = mutableListOf<ThreadTarget>()
    open("![fleet](shots/fleet.png)\n\n![hidden](shots/hidden.png)\n", shelf, opened::add) {
      assertTrue(labels(it).toString(), "reports/t1/shots/hidden.png" in labels(it))
      Taps(it).tap("fleet")
    }
    assertEquals(
      listOf(
        "/api/v1/doc/reports/t1/shots/fleet.png?raw",
        "/api/v1/doc/reports/t1/shots/hidden.png?raw",
        "/api/v1/doc/shots/fleet.png?raw"
      ),
      shelf.asked.sorted()
    )
    assertEquals(listOf<ThreadTarget>(ThreadTarget.Doc("shots/fleet.png")), opened)
  }

  @Test
  fun aWebAddressOrAPathTheViewerCouldNotOpenIsNeverRead() {
    paparazzi.unsafeUpdateConfig(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 6000))
    val refused =
      listOf(
        "../../../secrets.png",
        "%2e%2e/%2e%2e/%2e%2e/secrets.png",
        "/etc/shadow.png",
        "file:///etc/shadow.png",
        "//example.test/a.png",
        "data:image/png;base64,AAAA",
        "a%5Cb.png"
      )
    val source =
      refused.joinToString("") { "![refused]($it)\n\n" } +
        "![web](https://example.test/a.png)\n\n" +
        "Inline ![web too](http://example.test/b.png) and ![up](../../../../x.png).\n"
    val shelf = Shelf(emptySet())
    val opened = mutableListOf<ThreadTarget>()
    open(source, shelf, opened::add) {
      val seen = labels(it)
      refused.forEach { path -> assertTrue("$path in $seen", path in seen) }
      follow(it, "web")
    }
    assertEquals(emptyList<String>(), shelf.asked.toList())
    assertEquals(listOf<ThreadTarget>(ThreadTarget.Browser("https://example.test/a.png")), opened)
  }

  @Test
  fun aLinkToAPictureOpensTheFileThatIsThere() {
    val shelf = Shelf(setOf("shots/x.png"))
    val opened = mutableListOf<ThreadTarget>()
    open("Open [the shot](shots/x.png) or see ![this one](shots/y.png) inline.\n", shelf, opened::add) {
      assertEquals(emptyList<String>(), shelf.asked.toList())
      follow(it, "the shot")
    }
    assertEquals(listOf("/api/v1/doc/reports/t1/shots/x.png", "/api/v1/doc/shots/x.png"), shelf.asked.toList())
    assertEquals(listOf<ThreadTarget>(ThreadTarget.Doc("shots/x.png")), opened)
  }

  @Test
  fun onlyThePicturesNearTheViewAreHeld() {
    val source = (1..60).joinToString("") { "- ![shot $it](shots/$it.png)\n" }
    val shelf = Shelf((1..60).map { "reports/t1/shots/$it.png" }.toSet())
    play(
      read(source),
      AttachmentLoader(shelf, Dispatchers.Unconfined),
      steps =
        mapOf(
          10 to
            { view: View ->
              val drawn = labels(view).groupingBy { it }.eachCount().count { it.key.startsWith("shot ") && it.value == 2 }
              assertTrue("$drawn pictures held", drawn in 1..16)
              assertTrue("${shelf.asked.size} pictures read", shelf.asked.size < 40)
            }
        )
    )
  }

  @Test
  fun aPictureThatArrivesAboveTheViewDoesNotMoveTheText() {
    val held = Queued()
    val shelf = Shelf(setOf("reports/t1/shots/a.png"))
    var before = 0f
    var after = 0f
    play(
      read("![top](shots/a.png)\n\n" + filler(60)),
      AttachmentLoader(shelf, held),
      steps =
        mapOf(
          4 to { view: View -> scroll(view, 120f) },
          7 to { view: View -> before = Taps(view).rect("line 3").top },
          8 to { _: View -> held.release() },
          16 to
            { view: View ->
              after = Taps(view).rect("line 3").top
              assertTrue(labels(view).toString(), labels(view).count { it == "top" } == 2)
            }
        )
    )
    assertEquals(before, after, 2f)
  }

  @Test
  fun backFromAPictureReturnsToTheSameLine() {
    val shelf = Shelf((1..6).map { "reports/t1/shots/$it.png" }.toSet())
    val source = (1..6).joinToString("") { "![shot $it](shots/$it.png)\n\n" } + filler(60)
    var away by mutableStateOf(false)
    var before = "" to 0f
    var after = "" to 1f
    play(
      read(source),
      AttachmentLoader(shelf, Dispatchers.Unconfined),
      away = { away },
      steps =
        mapOf(
          4 to { view: View -> scroll(view, 2500f) },
          7 to { view: View -> scroll(view, 2500f) },
          10 to { view: View -> before = firstLine(view) },
          11 to { _: View -> away = true },
          14 to { _: View -> away = false },
          20 to { view: View -> after = firstLine(view) }
        )
    )
    assertEquals(before, after)
  }
}
