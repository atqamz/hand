package io.github.atqamz.handcompanion

import android.view.View
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.LocalSaveableStateRegistry
import androidx.compose.runtime.saveable.SaveableStateRegistry
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalView
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import java.util.TimeZone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test

private fun found(ref: String, title: String, state: String, project: String = "hand", parent: String = "", decisions: Int = 0) =
  TaskSearchRow(ref, title, state, project, parent, null, decisions)

private val results =
  TaskSearchData(
    page = 1,
    total = 4,
    pages = 1,
    groups =
      listOf(
        TaskSearchGroup(
          "Nov 20",
          3,
          listOf(
            found("t41", "Rename the session cookie", "passing"),
            found("t40", "Pin the luvus version in CI", "failing", "api", decisions = 1),
            found("t39", "Fix the flaky nightly test", "passing", parent = "t30")
          )
        ),
        TaskSearchGroup("Nov 19", 1, listOf(found("t38", "Add the alert feed to the contract", "idle", "api")))
      )
  )

private val filled =
  TaskSearchForm(q = "fix", status = "all", project = "hand", since = "2026-11-01", until = "2026-11-24")

private val applied = TaskSearchQuery("fix", "all", "hand", "2026-11-01", "2026-11-24")

private val base =
  TaskSearchState(supported = true, projects = listOf("hand", "api"), form = filled, applied = applied)

private val fleet =
  FleetState(
    name = "atlas",
    pill = Badge("blocked", Tone.Fail),
    waiting = 5,
    tone = Tone.Fail,
    loaded = true,
    tab = Tab.Tasks,
    tasks =
      TasksState(
        loaded = true,
        groups =
          listOf(
            TaskGroup(
              "Active",
              2,
              listOf(TaskRow("t41", "Rename the session cookie", "running"), TaskRow("t40", "Pin the luvus version in CI", "waiting"))
            )
          ),
        finished = 7
      )
  )

class TaskSearchScreenTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 3000))

  private fun shot(dark: Boolean, search: TaskSearchState) =
    paparazzi.snapshot {
      HandTheme(dark) {
        FleetScreen(
          "f000000000003",
          fleet,
          {},
          {},
          {},
          {},
          {},
          {},
          {},
          {},
          { _, _ -> },
          {},
          {},
          search = TaskSearchUi(search),
          chat = {}
        ) {}
      }
    }

  @Test fun idleLight() = shot(false, TaskSearchState(supported = true, projects = listOf("hand", "api")))

  @Test fun idleDark() = shot(true, TaskSearchState(supported = true, projects = listOf("hand", "api")))

  private fun sheet(dark: Boolean, search: TaskSearchState) =
    paparazzi.snapshot { HandTheme(dark) { TaskFilterPanel(TaskSearchUi(search), {}, {}, {}, {}) } }

  @Test fun oneProjectLight() = sheet(false, TaskSearchState(supported = true, projects = listOf("hand")))

  @Test fun sheetLight() = sheet(false, base)

  @Test fun sheetDark() = sheet(true, base)

  @Test fun undecidedLight() = shot(false, TaskSearchState(supported = null))

  @Test fun resultsLight() = shot(false, base.copy(result = results))

  @Test fun resultsDark() = shot(true, base.copy(result = results))

  @Test
  fun pagerLight() = shot(false, base.copy(result = results.copy(page = 2, pages = 3, total = 104)))

  @Test
  fun pagerDark() = shot(true, base.copy(result = results.copy(page = 2, pages = 3, total = 104)))

  @Test fun emptyLight() = shot(false, base.copy(result = TaskSearchData(total = 0, pages = 0)))

  @Test fun emptyDark() = shot(true, base.copy(result = TaskSearchData(total = 0, pages = 0)))

  @Test fun loadingLight() = shot(false, base.copy(busy = true))

  @Test fun loadingDark() = shot(true, base.copy(busy = true))

  @Test
  fun failedLight() = shot(false, base.copy(error = "since must be a date", retriable = false))

  @Test
  fun failedDark() = shot(true, base.copy(error = "The Board could not be reached."))

  @Test
  fun staleLight() = shot(false, base.copy(result = results, stale = "The Board could not be reached."))

  @Test
  fun staleDark() = shot(true, base.copy(result = results, stale = "The Board could not be reached."))
}

private class Asked {
  var searches = 0
  var clears = 0
  var shows = 0
  var closes = 0
  val picks = mutableListOf<String>()
  val days = mutableListOf<TaskDay>()

  fun ui(state: TaskSearchState) =
    TaskSearchUi(
      state,
      onStatus = { picks += "status=$it" },
      onProject = { picks += "project=$it" },
      onSince = { picks += "since=$it" },
      onUntil = { picks += "until=$it" },
      onSearch = { searches++ },
      onClear = { clears++ }
    )
}

class TaskFilterTest {
  private val frames = Frames()

  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5, snapshotHandler = frames)

  private fun drawn(content: @Composable () -> Unit, act: Taps.() -> Unit) {
    lateinit var view: View
    var drawn = false
    frames.onFrame = {
      Taps(view).act()
      drawn = true
    }
    paparazzi.snapshot {
      HandTheme(false) {
        view = LocalView.current
        content()
      }
    }
    assertTrue(drawn)
  }

  private fun tasksTab(ui: TaskSearchUi, act: Taps.() -> Unit) =
    drawn({ FleetScreen("f000000000003", fleet, {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, search = ui, chat = {}) {} }, act)

  @Test
  fun theTasksComeFirstAndTheFiltersWaitBehindOneButton() {
    val asked = Asked()
    tasksTab(asked.ui(TaskSearchState(supported = true, projects = listOf("hand", "api")))) {
      val names = labels()
      listOf("Status", "Since", "Until", "Project", "Clear").forEach { assertFalse(it, it in names) }
      assertTrue(rect("Rename the session cookie").top < rect("Needs").top / 3)
      listOf("Search", "Filters").forEach { assertTrue(it, size(it).second >= 48f) }
    }
  }

  @Test
  fun theLineSaysStaleOnlyUnderAResult() {
    val why = "The Board could not be reached."
    listOf(base.copy(result = results, stale = why) to true, base.copy(error = why, stale = why) to false).forEach { (state, said) ->
      tasksTab(Asked().ui(state)) { assertEquals(said, "Stale · $why" in labels()) }
    }
  }

  @Test
  fun anAppliedFilterIsOneLineWithClear() {
    val asked = Asked()
    tasksTab(asked.ui(base.copy(result = results))) {
      assertTrue("4 tasks · “fix” · Every status · hand · 1 Nov 2026 – 24 Nov 2026" in labels())
      assertTrue(size("Clear").second >= 48f)
      tap("Clear")
    }
    assertEquals(1, asked.clears)
  }

  @Test
  fun theSearchKeyAndTheSearchIconBothSearch() {
    val asked = Asked()
    tasksTab(asked.ui(TaskSearchState(supported = true, form = TaskSearchForm(q = "fix")))) {
      search()
      tap("Search")
    }
    assertEquals(2, asked.searches)
  }

  @Test
  fun theSheetPicksEveryFilterAndSendsOnlyOnShowTasks() {
    val asked = Asked()
    drawn({
      TaskFilterPanel(asked.ui(base), { asked.closes++ }, { asked.shows++ }, { asked.clears++ }) { asked.days += it }
    }) {
      assertEquals(emptyList<String>(), undersized())
      listOf("Default", "Done and abandoned", "Every status", "Done", "Abandoned", "Active", "Inbox", "All projects", "hand", "api")
        .forEach { assertTrue(it, size(it).second >= 48f) }
      tap("Done and abandoned")
      tap("api")
      tap("From 1 Nov 2026")
      tap("To 24 Nov 2026")
      assertEquals(0, asked.shows)
      tap("Show tasks")
      tap("Clear")
      tap("Close")
    }
    assertEquals(listOf("status=finished", "project=api"), asked.picks)
    assertEquals(listOf(TaskDay.Since, TaskDay.Until), asked.days)
    assertEquals(listOf(1, 1, 1), listOf(asked.shows, asked.clears, asked.closes))
  }

  private var tab by mutableStateOf(Tab.Tasks)

  private fun walked(content: @Composable () -> Unit, vararg steps: () -> Unit) {
    var frame = 0
    var next = 0
    frames.onFrame = { if (++frame % 3 == 0 && next < steps.size) steps[next++]() }
    paparazzi.gif(start = 0L, end = (steps.size + 1) * 300L, fps = 10) { HandTheme(false) { content() } }
    assertEquals(steps.size, next)
  }

  @Composable
  private fun TasksTab(ui: TaskSearchUi) =
    FleetScreen("f000000000003", fleet.copy(tab = tab), {}, {}, {}, {}, {}, {}, {}, {}, { _, _ -> }, {}, {}, search = ui, chat = {}) {}

  private fun top(label: String) = Taps(windows().last { label in Taps(it).labels() })

  private fun tap(label: String): () -> Unit = { top(label).tap(label) }

  private fun shown(label: String) = windows().any { label in Taps(it).labels() }

  private val sent = listOf("status=all", "project=hand", "since=2026-11-01", "until=2026-11-24")

  @Test
  fun filtersOpensTheSheetAndOnlyShowTasksWritesThePicksAndSearches() {
    val asked = Asked()
    walked(
      { TasksTab(asked.ui(base)) },
      { assertFalse(shown("Filter tasks")) },
      tap("Filters"),
      tap("Done and abandoned"),
      tap("api"),
      { assertEquals(emptyList<String>() to 0, asked.picks to asked.searches) },
      tap("Show tasks"),
      { assertFalse(shown("Filter tasks")) }
    )
    assertEquals(listOf("status=finished", "project=api", "since=2026-11-01", "until=2026-11-24"), asked.picks)
    assertEquals(1, asked.searches)
  }

  @Test
  fun picksThatWereNeverSentGoWithTheSheet() {
    val asked = Asked()
    walked(
      { TasksTab(asked.ui(base)) },
      tap("Filters"),
      tap("Done"),
      { tab = Tab.Needs },
      { tab = Tab.Tasks },
      { assertFalse(shown("Filter tasks")) },
      tap("Search"),
      tap("Filters"),
      tap("Inbox"),
      tap("Close"),
      { assertFalse(shown("Filter tasks")) },
      tap("Filters"),
      { assertEquals(emptyList<String>(), asked.picks) },
      tap("Show tasks")
    )
    assertEquals(sent, asked.picks)
  }

  @Test
  fun clearInTheSheetClearsAndClosesIt() {
    val asked = Asked()
    walked({ TasksTab(asked.ui(base)) }, tap("Filters"), tap("Clear"), { assertFalse(shown("Filter tasks")) })
    assertEquals(1, asked.clears)
    assertEquals(emptyList<String>(), asked.picks)
  }

  @Test
  fun fromAndToEachTakeTheirOwnDayFromThePicker() {
    val asked = Asked()
    walked(
      { TasksTab(asked.ui(base)) },
      tap("Filters"),
      tap("From 1 Nov 2026"),
      tap("Monday, November 9, 2026"),
      tap("OK"),
      { assertTrue(shown("From 9 Nov 2026") && shown("To 24 Nov 2026")) },
      tap("To 24 Nov 2026"),
      tap("Any day"),
      { assertTrue(shown("From 9 Nov 2026") && shown("To any day")) },
      tap("Show tasks")
    )
    assertEquals(listOf("status=all", "project=hand", "since=2026-11-09", "until="), asked.picks)
  }

  @Test
  fun theOpenSheetKeepsItsPicksWhenTheScreenIsBuiltAgain() {
    val asked = Asked()
    var registry by mutableStateOf<SaveableStateRegistry?>(SaveableStateRegistry(null) { true })
    var saved = emptyMap<String, List<Any?>>()
    walked(
      { registry?.let { CompositionLocalProvider(LocalSaveableStateRegistry provides it) { TasksTab(asked.ui(base)) } } },
      tap("Filters"),
      tap("api"),
      {
        saved = checkNotNull(registry).performSave()
        registry = null
      },
      { assertFalse(shown("Filter tasks")) },
      { registry = SaveableStateRegistry(saved) { true } },
      tap("Show tasks")
    )
    assertEquals(listOf("status=all", "project=api", "since=2026-11-01", "until=2026-11-24"), asked.picks)
  }

  @Test
  fun aPickedDayIsTheSameDayEastAndWestOfUtc() {
    val zone = TimeZone.getDefault()
    try {
      listOf("Pacific/Auckland", "America/Los_Angeles").forEach {
        TimeZone.setDefault(TimeZone.getTimeZone(it))
        assertEquals("2026-11-01", dayValue(1_793_491_200_000))
        assertEquals(1_793_491_200_000, dayMillis("2026-11-01"))
        assertEquals("1 Nov 2026", dayLabel("2026-11-01"))
      }
    } finally {
      TimeZone.setDefault(zone)
    }
  }
}
