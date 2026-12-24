package io.github.atqamz.handcompanion

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

private const val PAIR_SIDE_BY_SIDE_DP = 600

@Composable
internal fun PictureRow(fleet: String, pictures: List<Picture>, onTarget: (ThreadTarget) -> Unit) {
  val side = pictures.size > 1 && LocalConfiguration.current.screenWidthDp >= PAIR_SIDE_BY_SIDE_DP
  if (side) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
      pictures.forEach { PictureBlock(fleet, it, onTarget, Modifier.weight(1f)) }
    }
  } else {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      pictures.forEach { PictureBlock(fleet, it, onTarget, Modifier.fillMaxWidth()) }
    }
  }
}

@Composable
internal fun PictureBlock(
  fleet: String,
  picture: Picture,
  onTarget: (ThreadTarget) -> Unit,
  modifier: Modifier = Modifier
) {
  val loader = LocalAttachments.current
  val loaded by
    produceState<Loaded>(
      loader.cachedPicture(fleet, picture.path)?.let { Loaded.Ready(it) } ?: Loaded.Busy,
      fleet,
      picture.path
    ) {
      if (value is Loaded.Busy) {
        value = loader.picture(fleet, picture.path)?.let { Loaded.Ready(it) } ?: Loaded.Failed
      }
    }
  PictureCard(picture, loaded, modifier) { onTarget(ThreadTarget.Doc(picture.path)) }
}

internal class FigurePage(val list: LazyListState, val scope: CoroutineScope) {
  var top = 0f
}

internal val LocalFigurePage = compositionLocalOf<FigurePage?> { null }

@Composable
internal fun FigureBlock(fleet: String, figure: MdFigure, onTarget: (ThreadTarget) -> Unit) = key(figure) {
  val loader = LocalAttachments.current
  val page = LocalFigurePage.current
  val density = LocalDensity.current
  val screen = with(density) { LocalConfiguration.current.screenHeightDp.dp.toPx() }
  var path by rememberSaveable { mutableStateOf(figure.paths.firstOrNull() ?: figure.written) }
  var height by rememberSaveable { mutableIntStateOf(0) }
  var drawn by rememberSaveable { mutableIntStateOf(0) }
  var near by remember { mutableStateOf<Boolean?>(null) }
  val loaded by
    produceState(
      if (figure.paths.isEmpty()) Loaded.Failed
      else loader.cachedPicture(fleet, path)?.let { Loaded.Ready(it) } ?: Loaded.Busy,
      fleet,
      near
    ) {
      if (near == false && value is Loaded.Ready) value = Loaded.Busy
      if (near == true && value is Loaded.Busy) {
        val (found, bitmap) = loader.firstPicture(fleet, figure.paths)
        path = found
        value = bitmap?.let { Loaded.Ready(it) } ?: Loaded.Failed
      }
    }
  val placed =
    Modifier.fillMaxWidth()
      .onGloballyPositioned {
        val y = it.positionInRoot().y
        val now = it.size.height
        near = y < 2 * screen && y + now > -screen
        if (page != null && height > 0 && now != height && y < page.top) {
          val grown = (now - height).toFloat()
          page.scope.launch { page.list.dispatchRawDelta(grown) }
        }
        height = now
        if (loaded is Loaded.Ready) drawn = now
      }
      .heightIn(min = if (loaded is Loaded.Busy) with(density) { drawn.toDp() } else 0.dp)
  val open = { onTarget(ThreadTarget.Doc(path)) }
  PictureCard(
    Picture(figure.caption, path),
    loaded,
    placed,
    open.takeUnless { figure.paths.isEmpty() || loaded is Loaded.Busy }
  )
}

@Composable
internal fun PictureCard(
  picture: Picture,
  loaded: Loaded,
  modifier: Modifier = Modifier,
  onOpen: (() -> Unit)?
) {
  val hand = LocalHand.current
  val shape = RoundedCornerShape(8.dp)
  Column(
    modifier
      .clip(shape)
      .background(hand.card)
      .border(1.dp, hand.line, shape)
      .then(if (onOpen == null) Modifier else Modifier.clickable(role = Role.Button, onClick = onOpen))
      .padding(8.dp),
    verticalArrangement = Arrangement.spacedBy(6.dp)
  ) {
    when (loaded) {
      is Loaded.Ready ->
        Image(
          loaded.bitmap.asImageBitmap(),
          contentDescription = picture.caption.ifEmpty { picture.path },
          modifier = Modifier.fillMaxWidth().heightIn(max = 360.dp).clip(RoundedCornerShape(4.dp)),
          contentScale = ContentScale.Fit
        )
      Loaded.Busy -> Text("loading", color = hand.muted, style = type.bodySmall)
      Loaded.Failed -> Text("could not load", color = hand.muted, style = type.bodySmall)
    }
    if (picture.caption.isNotEmpty()) Text(picture.caption, style = type.bodyMedium)
    if (loaded !is Loaded.Ready) Text(picture.path, color = hand.muted, style = type.bodySmall)
  }
}
