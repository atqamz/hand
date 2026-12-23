package io.github.atqamz.handcompanion

import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

data class LiveEvent(
  val fleet: String,
  val topic: String,
  val json: String,
  val gap: Boolean = false
)

data class LinkState(val fleet: String, val state: String, val since: Long)

data class Stream(val down: Boolean = false, val drops: Int = 0)

class LiveBus(capacity: Int = 64) {
  companion object {
    val shared = LiveBus()
  }

  private val wire = Json { ignoreUnknownKeys = true }
  private val mutable =
    MutableSharedFlow<LiveEvent>(
      extraBufferCapacity = capacity,
      onBufferOverflow = BufferOverflow.DROP_OLDEST
    )
  val events: SharedFlow<LiveEvent> = mutable.asSharedFlow()

  private val mutableLink =
    MutableSharedFlow<LinkState>(
      extraBufferCapacity = 16,
      onBufferOverflow = BufferOverflow.DROP_OLDEST
    )
  val links: SharedFlow<LinkState> = mutableLink.asSharedFlow()

  internal val linkSubscribers: StateFlow<Int> get() = mutableLink.subscriptionCount
  internal val eventSubscribers: StateFlow<Int> get() = mutable.subscriptionCount

  private val streams = MutableStateFlow(emptyMap<String, Stream>())

  private val pages = mutableMapOf<String, Int>()

  fun stream(fleet: String): Stream = streams.value[fleet] ?: Stream()

  fun down(fleet: String) =
    streams.update {
      val held = it[fleet] ?: Stream()
      if (held.down) it else it + (fleet to Stream(down = true, drops = held.drops + 1))
    }

  private fun up(fleet: String) =
    streams.update {
      val held = it[fleet] ?: Stream()
      if (held.down) it + (fleet to held.copy(down = false)) else it
    }

  suspend fun recover(
    fleet: String,
    since: Stream,
    pollMillis: Long,
    ended: () -> Boolean,
    read: suspend () -> Unit
  ) {
    var seen = if (since.down) since.drops - 1 else since.drops
    streams
      .map { it[fleet] ?: Stream() }
      .distinctUntilChanged()
      .collectLatest {
        if (it.down) {
          while (!ended()) {
            delay(pollMillis)
            read()
          }
        } else if (it.drops != seen && !ended()) {
          read()
          seen = it.drops
        }
      }
  }

  @Synchronized
  fun publish(fleet: String, topic: String, json: String) {
    if (topic == "hello") pages.remove(fleet)
    val gap = topic == "timeline" && gap(fleet, json)
    mutable.tryEmit(LiveEvent(fleet, topic, json, gap))
  }

  @Synchronized
  fun link(fleet: String, state: String, since: Long) {
    if (state == "live") up(fleet) else down(fleet)
    mutableLink.tryEmit(LinkState(fleet, state, since))
  }

  @Synchronized
  fun reset() {
    pages.clear()
  }

  private fun gap(fleet: String, json: String): Boolean {
    val root =
      try {
        wire.parseToJsonElement(json).jsonObject
      } catch (_: Exception) {
        return false
      }
    val from = root["from"]?.jsonPrimitive?.intOrNull ?: return false
    val to = root["to"]?.jsonPrimitive?.intOrNull ?: return false
    val snapshot = root["snapshot"]?.jsonPrimitive?.booleanOrNull == true
    val previous = pages[fleet]
    pages[fleet] = to
    return !snapshot && previous != null && previous != from
  }
}
