package io.github.atqamz.handcompanion

import android.app.Notification
import android.app.NotificationManager
import android.content.Intent

object Channels {
  const val SERVICE = "service"
  const val DECISIONS = "decisions"
  const val NEEDS = "needs"
  const val PROGRESS = "progress"
}

data class ChannelSpec(val id: String, val name: String, val importance: Int)

val channelSpecs =
  listOf(
    ChannelSpec(Channels.SERVICE, "Connection", NotificationManager.IMPORTANCE_LOW),
    ChannelSpec(Channels.DECISIONS, "Decisions", NotificationManager.IMPORTANCE_HIGH),
    ChannelSpec(Channels.NEEDS, "Needs you", NotificationManager.IMPORTANCE_HIGH),
    ChannelSpec(Channels.PROGRESS, "Progress", NotificationManager.IMPORTANCE_DEFAULT)
  )

val channelIds = channelSpecs.map { it.id }

private val NEEDS_KINDS =
  setOf(
    "attempt.blocked",
    "attempt.limited",
    "attempt.failed",
    "supervisor.blocked",
    "supervisor.limited",
    "supervisor.stalled"
  )

private const val OPEN_PREFIX = "handboard://open/"

const val THIS_PHONE_ACTION = "io.github.atqamz.handcompanion.THIS_PHONE"

data class Tap(val action: String?, val uri: String?)

data class NoticeSpec(
  val tag: String,
  val title: String,
  val text: String,
  val channel: String,
  val tapUri: String?,
  val visibility: Int,
  val subText: String? = null
)

fun channelFor(kind: String): String =
  when {
    kind == "decision.asked" -> Channels.DECISIONS
    kind in NEEDS_KINDS -> Channels.NEEDS
    else -> Channels.PROGRESS
  }

fun deliver(enabled: Boolean, notify: () -> Unit): Boolean {
  if (!enabled) return false
  notify()
  return true
}

fun alertSpec(
  fleetId: String,
  fleetName: String,
  kind: String,
  reference: String,
  text: String,
  link: String?,
  host: String? = null
): NoticeSpec =
  NoticeSpec(
    tag = "$fleetId/$reference",
    title = "${fleetName.ifBlank { fleetId }} · $reference",
    text = text,
    channel = channelFor(kind),
    tapUri = link?.takeIf { it.startsWith(OPEN_PREFIX) },
    visibility = Notification.VISIBILITY_PRIVATE,
    subText = host
  )

fun unpairedSpec(fleetId: String, fleetName: String?, host: String? = null): NoticeSpec =
  NoticeSpec(
    tag = "$fleetId/unpaired",
    title = "Hand",
    text = "No longer paired with ${fleetName?.ifBlank { null } ?: fleetId}",
    channel = Channels.NEEDS,
    tapUri = null,
    visibility = Notification.VISIBILITY_PRIVATE,
    subText = host
  )

fun unreadableSpec(): NoticeSpec =
  NoticeSpec(
    tag = "sessions/unreadable",
    title = "Hand",
    text = "Pairings could not be read; check the app",
    channel = Channels.NEEDS,
    tapUri = null,
    visibility = Notification.VISIBILITY_PRIVATE
  )

fun stoppedSpec(): NoticeSpec =
  NoticeSpec(
    tag = "alerts/stopped",
    title = "Alerts are not arriving",
    text = "Android stopped the alert service. Open Hand to start it again.",
    channel = Channels.NEEDS,
    tapUri = null,
    visibility = Notification.VISIBILITY_PUBLIC
  )

interface Tray {
  fun shown(): Map<String, Long>

  fun remove(tag: String)
}

object NoTray : Tray {
  override fun shown() = emptyMap<String, Long>()

  override fun remove(tag: String) = Unit
}

private val SETTLING_REF = Regex("""[ad]\d+""")

private val ATTEMPT_ITEMS = setOf("worker", "limited", "quiet", "long", "failure", "kept")

class Settling(private val fleet: String) {
  private val waited = mutableMapOf<String, Pair<Long, Boolean>>()

  fun open(shown: Map<String, Long>): Map<String, Long> =
    shown.filterKeys { it.startsWith("$fleet/") && SETTLING_REF.matches(it.removePrefix("$fleet/")) }

  fun settled(shown: Map<String, Long>, needs: Needs, supervised: Boolean): Set<String> {
    val listed =
      needs.items
        .mapNotNull {
          when (it.kind) {
            "decision" -> it.ref
            in ATTEMPT_ITEMS -> it.attempt ?: it.ref
            else -> null
          }
        }
        .toSet()
    return shown
      .filter { (tag, posted) ->
        val ref = tag.removePrefix("$fleet/")
        if (ref in listed) waited[tag] = posted to supervised
        ref !in listed &&
          needs.more == 0 &&
          (ref.startsWith('d') ||
            waited[tag] == posted to true ||
            !supervised && waited[tag] == posted to false)
      }
      .keys
  }
}

fun tapOf(spec: NoticeSpec?): Tap =
  when {
    spec == null -> Tap(THIS_PHONE_ACTION, null)
    spec.tapUri != null -> Tap(Intent.ACTION_VIEW, spec.tapUri)
    else -> Tap(null, null)
  }
