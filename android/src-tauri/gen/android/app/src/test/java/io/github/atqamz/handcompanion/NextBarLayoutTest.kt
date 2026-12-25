package io.github.atqamz.handcompanion

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.android.resources.Density
import org.junit.Rule
import org.junit.Test

private val barSmall =
  DeviceConfig.PIXEL_5.copy(screenHeight = 1280, screenWidth = 720, xdpi = 320, ydpi = 320, density = Density.XHIGH)

private val barFailed = entriesOf(listOf(Need("failure", "f1", "Flaky test", "FAILED", "fail", attempt = "a58"))).first()

private val barNoSup =
  entriesOf(listOf(Need("nosup", "s3", "Supervisor is not running", "NO SUPERVISOR", "fail"))).first()

class NextBarLayoutTest {
  @get:Rule
  val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5)

  @Test
  fun aSmallPhoneAtLargeTextShowsTheWholeFailedOffer() {
    paparazzi.unsafeUpdateConfig(deviceConfig = barSmall.copy(fontScale = 1.5f))
    paparazzi.snapshot {
      HandTheme(false) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
          PageNextBar(true, true, Offer(barFailed, 2), {}, {}, { 0 })
        }
      }
    }
  }

  @Test
  fun aUsualPhoneAtLargeTextShowsTheWholeNoSupervisorOffer() {
    paparazzi.unsafeUpdateConfig(deviceConfig = DeviceConfig.PIXEL_5.copy(fontScale = 1.5f))
    paparazzi.snapshot {
      HandTheme(false) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
          PageNextBar(true, true, Offer(barNoSup, 3), {}, {}, { 0 })
        }
      }
    }
  }
}
