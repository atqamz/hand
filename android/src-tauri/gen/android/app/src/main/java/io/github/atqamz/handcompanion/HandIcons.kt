package io.github.atqamz.handcompanion

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.unit.dp
import java.util.Locale
import kotlin.math.cos
import kotlin.math.sin

private class Shape(val data: String, val fill: Boolean = false, val stroke: Boolean = true)

private fun icon(name: String, vararg shapes: Shape): ImageVector {
  val builder = ImageVector.Builder(name, 16.dp, 16.dp, 16f, 16f)
  for (shape in shapes) {
    builder.addPath(
      addPathNodes(shape.data),
      fill = if (shape.fill) SolidColor(Color.Black) else null,
      stroke = if (shape.stroke) SolidColor(Color.Black) else null,
      strokeLineWidth = 1.5f,
      strokeLineCap = StrokeCap.Round,
      strokeLineJoin = StrokeJoin.Round
    )
  }
  return builder.build()
}

private const val RING = "M8 1.75a6.25 6.25 0 1 0 0 12.5a6.25 6.25 0 1 0 0-12.5z"

private fun dashedRing(): String =
  (0 until 9).joinToString(" ") { index ->
    fun point(degrees: Int): String {
      val radians = Math.toRadians(degrees.toDouble())
      val x = 8 + 6.25 * sin(radians)
      val y = 8 - 6.25 * cos(radians)
      return String.format(Locale.ROOT, "%.2f %.2f", x, y)
    }
    "M${point(index * 40)} A6.25 6.25 0 0 1 ${point(index * 40 + 20)}"
  }

object HandIcons {
  val Mark =
    icon(
      "mark",
      Shape("M8 1.5a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13z"),
      Shape("M8 3.3v1"),
      Shape("M8 8l2.9-3.9"),
      Shape("M8 7.2a.8.8 0 1 0 0 1.6a.8.8 0 1 0 0-1.6z", fill = true)
    )
  val Failure = icon("failure", Shape(RING), Shape("M5.75 5.75l4.5 4.5M10.25 5.75l-4.5 4.5"))
  val Running =
    icon(
      "running",
      Shape("M8 1.75a6.25 6.25 0 1 0 6.25 6.25"),
      Shape("M8 5.25a2.75 2.75 0 1 0 0 5.5a2.75 2.75 0 1 0 0-5.5z", fill = true)
    )
  val Passing = icon("passing", Shape(RING), Shape("M5.25 8.25l1.9 1.9 3.6-4"))
  val Idle = icon("idle", Shape(dashedRing()))
  val Stop =
    icon(
      "stop",
      Shape("M5 4h6a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1z", fill = true, stroke = false)
    )
  val Waiting =
    icon(
      "waiting",
      Shape(RING),
      Shape("M5 8h.01M8 8h.01M11 8h.01")
    )
  val Warning = icon("warning", Shape("M8 2.25l6.25 11.25H1.75z"), Shape("M8 6.25v3.5M8 11.6h.01"))
  val Back = icon("back", Shape("M13 8H3M7.25 3.75L3 8l4.25 4.25"))
  val Search = icon("search", Shape("M7 2.5a4.5 4.5 0 1 0 0 9a4.5 4.5 0 1 0 0-9z"), Shape("M10.25 10.25L13.5 13.5"))
  val Filter = icon("filter", Shape("M2.5 4.5h11M4.5 8h7M6.5 11.5h3"))
  val Close = icon("close", Shape("M4 4l8 8M12 4l-8 8"))
  val Scan =
    icon(
      "scan",
      Shape("M2.5 5.5v-3h3M10.5 2.5h3v3M13.5 10.5v3h-3M5.5 13.5h-3v-3"),
      Shape("M6.25 6.25h3.5v3.5h-3.5z")
    )
  val Chevron = icon("chevron", Shape("M4 6l4 4 4-4"))
  val Down = icon("down", Shape("M8 2.5v10M3.75 8.25L8 12.5l4.25-4.25"))
  val Copy =
    icon(
      "copy",
      Shape("M5.5 7A1.5 1.5 0 0 1 7 5.5h6A1.5 1.5 0 0 1 14.5 7v6a1.5 1.5 0 0 1-1.5 1.5H7A1.5 1.5 0 0 1 5.5 13z"),
      Shape("M3.5 10.5H3A1.5 1.5 0 0 1 1.5 9V3A1.5 1.5 0 0 1 3 1.5h6A1.5 1.5 0 0 1 10.5 3v.5")
    )
  val Copied = icon("copied", Shape("M3 8.5l3.5 3.5L13 4.5"))
  val File =
    icon(
      "file",
      Shape("M4 1.75h5l3 3v9.5H4z"),
      Shape("M9 1.75v3h3")
    )
  val OpenOut =
    icon(
      "open-out",
      Shape("M9.5 2.5H4A1.5 1.5 0 0 0 2.5 4v8A1.5 1.5 0 0 0 4 13.5h8a1.5 1.5 0 0 0 1.5-1.5V9"),
      Shape("M8 8l5-5M9.5 3H13v3.5")
    )
  val Save =
    icon(
      "save",
      Shape("M8 2v8.25M4.75 7.25L8 10.5l3.25-3.25"),
      Shape("M2.5 10.75v2.5h11v-2.5")
    )
  val Share =
    icon(
      "share",
      Shape("M8 10.5V2M4.75 5.25L8 2l3.25 3.25"),
      Shape("M2.5 9v3.75h11V9")
    )
  val Volume =
    icon(
      "volume",
      Shape("M2.5 6h2.5L8.5 3v10L5 9.5H2.5z"),
      Shape("M10.5 5.5a3.5 3.5 0 0 1 0 5"),
      Shape("M12.5 3.5a6.5 6.5 0 0 1 0 9")
    )
  val Muted =
    icon(
      "muted",
      Shape("M2.5 6h2.5L8.5 3v10L5 9.5H2.5z"),
      Shape("M10.5 6l4 4M14.5 6l-4 4")
    )
  val FullScreen =
    icon(
      "full-screen",
      Shape("M2.5 6V2.5H6"),
      Shape("M10 2.5h3.5V6"),
      Shape("M13.5 10v3.5H10"),
      Shape("M6 13.5H2.5V10")
    )
  val FullScreenExit =
    icon(
      "full-screen-exit",
      Shape("M6 2.5V6H2.5"),
      Shape("M10 2.5V6h3.5"),
      Shape("M13.5 10H10v3.5"),
      Shape("M2.5 10H6v3.5")
    )
  val Needs = icon("needs", Shape("M2.75 3.25h10.5v9.5H2.75z"), Shape("M8 3.25v9.5"))
  val Tasks = icon("tasks", Shape("M6 4.5h7.5M6 8h7.5M6 11.5h7.5M2.5 4.5h.01M2.5 8h.01M2.5 11.5h.01"))
  val Chat = icon("chat", Shape("M2.5 3.25h11v7.5H8L5 13.5v-2.75H2.5z"))
  val More =
    icon(
      "more",
      Shape(
        "M8 2.25a1.25 1.25 0 1 0 0 2.5a1.25 1.25 0 1 0 0-2.5z" +
          "M8 6.75a1.25 1.25 0 1 0 0 2.5a1.25 1.25 0 1 0 0-2.5z" +
          "M8 11.25a1.25 1.25 0 1 0 0 2.5a1.25 1.25 0 1 0 0-2.5z",
        fill = true,
        stroke = false
      )
    )
}
