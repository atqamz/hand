package io.github.atqamz.handcompanion

import android.view.View
import android.view.ViewGroup
import androidx.compose.ui.InternalComposeUiApi
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.platform.ViewRootForTest
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsNode
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import app.cash.paparazzi.Snapshot
import app.cash.paparazzi.SnapshotHandler
import java.lang.reflect.Proxy

internal class Frames : SnapshotHandler {
  var onFrame: () -> Unit = {}

  override fun newFrameHandler(snapshot: Snapshot, frameCount: Int, fps: Int): SnapshotHandler.FrameHandler =
    Proxy.newProxyInstance(
      SnapshotHandler.FrameHandler::class.java.classLoader,
      arrayOf(SnapshotHandler.FrameHandler::class.java)
    ) { _, method, _ ->
      if (method.name == "handle") onFrame()
      null
    } as SnapshotHandler.FrameHandler

  override fun close() = Unit
}

private fun composed(view: View): List<View> =
  when (view) {
    is ViewRootForTest -> listOf(view)
    is ViewGroup -> (0 until view.childCount).flatMap { composed(view.getChildAt(it)) }
    else -> emptyList()
  }

internal fun windows(): List<View> {
  val global = Class.forName("android.view.WindowManagerGlobal")
  val views = global.getDeclaredField("mViews").apply { isAccessible = true }
  return (views.get(global.getMethod("getInstance").invoke(null)) as List<*>).flatMap { composed(it as View) }
}

@OptIn(InternalComposeUiApi::class)
internal class Taps(private val view: View) {
  fun size(label: String): Pair<Float, Float> {
    val node = nodes().first { label in names(it) && SemanticsActions.OnClick in it.config }
    val density = view.resources.displayMetrics.density
    return node.size.width / density to node.size.height / density
  }

  fun rect(label: String): Rect = rect(nodes().first { node -> names(node).any { it.startsWith(label) } })

  fun target(label: String): Rect = rect(nodes().first { label in names(it) && SemanticsActions.OnClick in it.config })

  fun visible(label: String): Rect = nodes().first { node -> names(node).any { it.startsWith(label) } }.boundsInRoot

  fun links(label: String): List<Int> =
    nodes()
      .flatMap { it.config.getOrNull(SemanticsProperties.Text).orEmpty() }
      .filter { it.text.startsWith(label) }
      .map { it.getLinkAnnotations(0, it.length).size }

  fun slider(): Rect = rect(nodes().first { SemanticsProperties.ProgressBarRangeInfo in it.config })

  private fun rect(node: SemanticsNode) =
    Rect(node.positionInRoot, Size(node.size.width.toFloat(), node.size.height.toFloat()))

  fun pressable(): List<Rect> =
    nodes().filter { SemanticsActions.OnClick in it.config }.map { it.boundsInRoot }.filter { !it.isEmpty }

  fun undersized(minDp: Float = 48f): List<String> {
    val density = view.resources.displayMetrics.density
    return nodes()
      .filter { SemanticsActions.OnClick in it.config }
      .filter { node ->
        val touch = node.touchBoundsInRoot
        val reach = if (names(node).any { it == "Back" || it == "Menu" }) touch.height else node.size.height.toFloat()
        reach / density < minDp
      }
      .map { "${names(it)} ${it.size.height / density}" }
  }

  private fun walk(node: SemanticsNode): List<SemanticsNode> =
    listOf(node) + node.children.flatMap(::walk)

  private fun nodes() = walk((view as ViewRootForTest).semanticsOwner.rootSemanticsNode)

  private fun names(node: SemanticsNode) =
    node.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty() +
      node.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text }

  fun labels() = nodes().flatMap(::names)

  fun leafHeight(label: String) =
    walk((view as ViewRootForTest).semanticsOwner.unmergedRootSemanticsNode).first { label in names(it) }.size.height

  fun height(label: String) = nodes().first { label in names(it) }.size.height

  fun announcedHeadings() =
    nodes()
      .filter { SemanticsProperties.LiveRegion in it.config && SemanticsProperties.Heading in it.config }
      .map { names(it).first() }

  fun search() {
    val field = nodes().first { SemanticsActions.OnImeAction in it.config }
    checkNotNull(field.config[SemanticsActions.OnImeAction].action).invoke()
  }

  fun state(label: String) = nodes().first { label in names(it) }.config.getOrNull(SemanticsProperties.StateDescription)

  fun disabled(label: String) =
    nodes().first { label in names(it) && SemanticsActions.OnClick in it.config }
      .config.contains(SemanticsProperties.Disabled)

  fun heading(label: String) = SemanticsProperties.Heading in nodes().first { label in names(it) }.config

  fun scroll(by: Float) {
    val list = nodes().first { SemanticsActions.ScrollBy in it.config }
    checkNotNull(list.config[SemanticsActions.ScrollBy].action).invoke(0f, by)
  }

  fun tap(label: String) {
    val node = nodes().first { label in names(it) && SemanticsActions.OnClick in it.config }
    checkNotNull(node.config[SemanticsActions.OnClick].action).invoke()
  }
}
