package io.github.atqamz.handcompanion

import android.content.Intent
import android.net.Uri
import androidx.core.content.IntentCompat

const val SHARE_NO_FLEET = "Pair a Hand host before sharing to it."

class Shared<U>(val streams: List<U>, val text: String)

sealed interface SharePlan {
  data object Wait : SharePlan

  data object Nowhere : SharePlan

  data class To(val fleet: String) : SharePlan

  data object Ask : SharePlan
}

fun <U> sharedOf(action: String?, streams: List<U>, text: String?): Shared<U>? {
  if (action != Intent.ACTION_SEND && action != Intent.ACTION_SEND_MULTIPLE) return null
  val said = text?.trim().orEmpty()
  return if (streams.isEmpty() && said.isEmpty()) null else Shared(streams, said)
}

fun sharePlan(state: FleetsState): SharePlan {
  if (!state.loaded) return SharePlan.Wait
  val ready = state.rows.filter { it.paired && !it.unreadable }
  return when (ready.size) {
    0 -> SharePlan.Nowhere
    1 -> SharePlan.To(ready.single().id)
    else -> SharePlan.Ask
  }
}

fun sharableFleets(state: FleetsState) = state.rows.filter { it.paired && !it.unreadable }

fun readShare(intent: Intent): Shared<Uri>? {
  val streams =
    when (intent.action) {
      Intent.ACTION_SEND ->
        listOfNotNull(IntentCompat.getParcelableExtra(intent, Intent.EXTRA_STREAM, Uri::class.java))
      Intent.ACTION_SEND_MULTIPLE ->
        IntentCompat.getParcelableArrayListExtra(intent, Intent.EXTRA_STREAM, Uri::class.java).orEmpty()
      else -> return null
    }
  val clip = intent.clipData
  val fromClip = if (streams.isEmpty() && clip != null) (0 until clip.itemCount).mapNotNull { clip.getItemAt(it).uri } else emptyList()
  val text = intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
  return sharedOf(intent.action, (streams + fromClip).filter { it.scheme == "content" }, text)
}
