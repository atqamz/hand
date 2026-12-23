package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.SoftwareKeyboardController
import androidx.compose.ui.unit.dp
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private val utc: TimeZone = TimeZone.getTimeZone("UTC")

private val hits =
  listOf(
    hit("i412", "operator", "Can you check the «amber» kiln schedule before the Friday release?", "2026-11-20T09:15:00Z"),
    hit("y388", "supervisor", "…moved the «amber» kiln job to the evening window and told the worker.", "2026-11-19T17:40:00Z"),
    hit("r57", "report", "Kiln schedule: «amber» profile verified on the staging board. Delivered.", "2026-11-18T11:02:00Z"),
    hit("d9", "decision", "Ship the «amber» profile now or wait for the next window?", "2026-11-17T08:30:00Z"),
    hit("t23", "task", "Verify the «amber» kiln profile", "2026-11-16T14:05:00Z")
  )

private val found = HistoryState(query = "amber", searched = "amber", hits = hits, total = hits.size)

private val many = found.copy(total = 31, more = true)

private val entry =
  HistoryOpen(
    hits[0],
    HistoryEntry(
      "i412",
      "operator",
      "2026-11-20T09:15:00Z",
      text = "Can you check the amber kiln schedule before the Friday release? The profile changed on Wednesday and I want the evening window kept free.",
      truncated = false
    ),
    loading = false
  )

class HistoryScreenTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2400))

  private fun shot(dark: Boolean, state: HistoryState) =
    paparazzi.snapshot {
      HandTheme(dark) {
        HistoryScreen(state, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, utc)
      }
    }

  @Test fun boxLight() = shot(false, HistoryState())

  @Test fun boxDark() = shot(true, HistoryState())

  @Test fun typedLight() = shot(false, HistoryState(query = "amber kiln"))

  @Test fun hitsLight() = shot(false, found)

  @Test fun hitsDark() = shot(true, found)

  @Test fun moreLight() = shot(false, many)

  @Test fun moreCappedLight() = shot(false, many.copy(limit = HISTORY_MAX))

  @Test fun searchingLight() = shot(false, HistoryState(query = "amber", searching = true))

  @Test fun emptyLight() = shot(false, HistoryState(query = "zzz", searched = "zzz"))

  @Test fun emptyDark() = shot(true, HistoryState(query = "zzz", searched = "zzz"))

  @Test
  fun errorLight() =
    shot(false, HistoryState(query = "amber", searched = "amber", problem = "The Board could not be reached."))

  @Test
  fun errorDark() =
    shot(true, HistoryState(query = "amber", searched = "amber", problem = "The Board could not be reached."))

  @Test
  fun staleLight() = shot(false, many.copy(problem = "The Board could not be reached."))

  @Test fun unpairedLight() = shot(false, HistoryState(unpaired = true))

  @Test fun entryLight() = shot(false, found.copy(open = entry))

  @Test fun entryDark() = shot(true, found.copy(open = entry))

  @Test fun entryLoadingLight() = shot(false, found.copy(open = HistoryOpen(hits[0])))

  @Test
  fun entryErrorLight() =
    shot(false, found.copy(open = HistoryOpen(hits[2], loading = false, problem = "no such entry")))

  @Test
  fun reportEntryLight() =
    shot(
      false,
      found.copy(
        open =
          HistoryOpen(
            hits[2],
            HistoryEntry("r57", "report", "2026-11-18T11:02:00Z", task = "t23", text = "Kiln schedule: amber profile verified.", truncated = true),
            loading = false
          )
      )
    )
}

class HistoryNoticeTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  private fun drawn(state: HistoryState): List<String> {
    lateinit var view: View
    var labels = emptyList<String>()
    frames.onFrame = { labels = Taps(view).labels() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        HistoryScreen(state, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, utc)
      }
    }
    return labels
  }

  @Test
  fun everyPageWithoutResultsSaysWhy() {
    val pages =
      listOf(
        HistoryState() to listOf("Search the conversation", HISTORY_HINT),
        HistoryState(query = "zzz", searched = "zzz") to listOf("No matches", "Nothing said here matches “zzz”."),
        HistoryState(unpaired = true) to
          listOf("No longer paired", "Pair this Companion again in the Hand window on the host.")
      )
    pages.forEach { (state, said) ->
      assertEquals(said, drawn(state).takeLast(2))
    }
  }

  private fun <T> read(state: HistoryState, height: Int? = null, keyboard: SoftwareKeyboardController? = null, act: Taps.() -> T): T {
    lateinit var view: View
    var result: T? = null
    frames.onFrame = { result = Taps(view).act() }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        CompositionLocalProvider(LocalSoftwareKeyboardController provides (keyboard ?: LocalSoftwareKeyboardController.current)) {
          Box(if (height == null) Modifier else Modifier.height(height.dp)) {
            HistoryScreen(state, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, utc)
          }
        }
      }
    }
    return result!!
  }

  private val messages =
    listOf(
      HistoryState(query = "zzz", searched = "zzz") to "No matches",
      HistoryState(query = "zzz", searched = "zzz", problem = "The Board did not answer.") to "Couldn't search.",
      HistoryState(unpaired = true) to "No longer paired"
    )

  @Test
  fun aResultWithoutMatchesIsAnnouncedAsAHeading() {
    messages.forEach { (state, title) -> assertEquals(listOf(title), read(state) { announcedHeadings() }) }
    assertEquals(emptyList<String>(), read(HistoryState()) { announcedHeadings() })
  }

  @Test
  fun aMessageKeepsItsRoomUnderTheKeyboardOfAPhoneOnItsSide() {
    messages.forEach { (state, title) -> assertTrue(title, read(state, 193) { height(title) > 0 }) }
    assertTrue(read(messages[1].first, 193) { height("Retry") > 0 })
  }

  @Test
  fun searchingClosesTheKeyboard() {
    var closed = 0
    val keyboard =
      object : SoftwareKeyboardController {
        override fun show() = Unit

        override fun hide() {
          closed++
        }
      }
    read(HistoryState(query = "amber"), keyboard = keyboard) { search() }
    read(HistoryState(query = "amber"), keyboard = keyboard) { tap("Search") }
    assertEquals(2, closed)
  }
}

