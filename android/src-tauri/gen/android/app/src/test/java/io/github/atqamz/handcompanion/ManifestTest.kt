package io.github.atqamz.handcompanion

import java.io.File
import javax.xml.parsers.DocumentBuilderFactory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element

private const val ANDROID = "http://schemas.android.com/apk/res/android"

private fun Element.named(name: String) = getAttributeNS(ANDROID, "name") == name

private fun Element.children(tag: String) =
  (0 until getElementsByTagName(tag).length).map { getElementsByTagName(tag).item(it) as Element }

private fun filterWith(activity: Element, vararg wanted: String) =
  activity.children("intent-filter").any { filter ->
    val names = (filter.children("action") + filter.children("category")).map { it.getAttributeNS(ANDROID, "name") }
    names.containsAll(wanted.toList())
  }

private fun hosts(activity: Element) =
  activity.children("data").filter { it.getAttributeNS(ANDROID, "scheme") == "handboard" }
    .map { it.getAttributeNS(ANDROID, "host") }

class ManifestTest {
  private val root =
    DocumentBuilderFactory.newInstance()
      .apply { isNamespaceAware = true }
      .newDocumentBuilder()
      .parse(File("src/main/AndroidManifest.xml"))
      .documentElement

  private val activities = root.children("activity")

  @Test
  fun handActivityIsTheLauncherAndTakesBothLinkHosts() {
    val hand = activities.single { it.named(".HandActivity") }
    assertTrue(filterWith(hand, "android.intent.action.MAIN", "android.intent.category.LAUNCHER"))
    assertEquals(listOf("c", "open"), hosts(hand).sorted())
    assertEquals("true", hand.getAttributeNS(ANDROID, "exported"))
    assertEquals("singleTask", hand.getAttributeNS(ANDROID, "launchMode"))
  }

  @Test
  fun rotationKeepsTheActivitySoPlaybackContinues() {
    val hand = activities.single { it.named(".HandActivity") }
    val changes = hand.getAttributeNS(ANDROID, "configChanges").split('|').toSet()
    assertTrue(
      "configChanges=$changes",
      changes.containsAll(setOf("orientation", "screenSize", "screenLayout", "smallestScreenSize", "keyboardHidden"))
    )
  }

  @Test
  fun handActivityIsTheOnlyActivity() {
    assertEquals(listOf(".HandActivity"), activities.map { it.getAttributeNS(ANDROID, "name") })
    assertTrue(root.children("activity-alias").isEmpty())
    assertEquals(1, activities.count { filterWith(it, "android.intent.category.LAUNCHER") })
  }

  @Test
  fun theNetworkStateIsReadSoTheServiceCanTellTheCoreAboutASwitch() {
    val permissions = root.children("uses-permission").map { it.getAttributeNS(ANDROID, "name") }
    assertTrue("android.permission.ACCESS_NETWORK_STATE" in permissions)
  }

  @Test
  fun theIdlePollNeedsAWakeLockAndNoExactAlarmPermission() {
    val permissions = root.children("uses-permission").map { it.getAttributeNS(ANDROID, "name") }
    assertTrue("android.permission.WAKE_LOCK" in permissions)
    assertFalse("android.permission.SCHEDULE_EXACT_ALARM" in permissions)
    assertFalse("android.permission.USE_EXACT_ALARM" in permissions)
  }

  @Test
  fun theAlarmReceiverIsPrivateAndTakesNoIntentFilter() {
    val receiver = root.children("receiver").single { it.named(".PollReceiver") }
    assertEquals("false", receiver.getAttributeNS(ANDROID, "exported"))
    assertTrue(receiver.children("intent-filter").isEmpty())
  }

  @Test
  fun theBootReceiverIsPrivateAndHearsOnlyBootAndUpdate() {
    val receivers = root.children("receiver")
    assertEquals(2, receivers.size)
    val receiver = receivers.single { it.named(".BootReceiver") }
    assertEquals("false", receiver.getAttributeNS(ANDROID, "exported"))
    val actions =
      receiver.children("intent-filter").single().children("action").map {
        it.getAttributeNS(ANDROID, "name")
      }
    assertEquals(
      setOf("android.intent.action.BOOT_COMPLETED", "android.intent.action.MY_PACKAGE_REPLACED"),
      actions.toSet()
    )
  }

  @Test
  fun noBuildTypeAddsItsOwnManifest() {
    assertFalse(File("src/debug/AndroidManifest.xml").exists())
  }

  @Test
  fun theAppPermitsNoCleartext() {
    val application = root.children("application").single()
    assertEquals("", application.getAttributeNS(ANDROID, "networkSecurityConfig"))
    assertEquals("", application.getAttributeNS(ANDROID, "usesCleartextTraffic"))
    assertFalse(File("src/main/res/xml/network_security_config.xml").exists())
  }

  @Test
  fun handIsInTheShareMenuForOneOrManyFilesAndText() {
    val hand = activities.single { it.named(".HandActivity") }
    fun typesFor(action: String) =
      hand.children("intent-filter")
        .filter { filter -> filter.children("action").any { it.named(action) } }
        .onEach { assertTrue(filterWith(hand, action, "android.intent.category.DEFAULT")) }
        .flatMap { filter -> filter.children("data").map { it.getAttributeNS(ANDROID, "mimeType") } }
    assertEquals(listOf("*/*"), typesFor("android.intent.action.SEND"))
    assertEquals(listOf("*/*"), typesFor("android.intent.action.SEND_MULTIPLE"))
  }

  @Test
  fun openWithAndShareCanSeeTheAppsThatTakeThem() {
    val queries = root.children("queries").single()
    val view = queries.children("intent").single { intent -> intent.children("action").single().named("android.intent.action.VIEW") }
    assertEquals(setOf("content"), view.children("data").map { it.getAttributeNS(ANDROID, "scheme") }.filter(String::isNotEmpty).toSet())
    assertEquals(setOf("*/*"), view.children("data").map { it.getAttributeNS(ANDROID, "mimeType") }.filter(String::isNotEmpty).toSet())
    val send = queries.children("intent").single { intent -> intent.children("action").single().named("android.intent.action.SEND") }
    assertEquals(setOf("*/*"), send.children("data").map { it.getAttributeNS(ANDROID, "mimeType") }.filter(String::isNotEmpty).toSet())
  }

  @Test
  fun theExportCacheIsSharedThroughThePrivateFileProvider() {
    val paths =
      DocumentBuilderFactory.newInstance()
        .apply { isNamespaceAware = true }
        .newDocumentBuilder()
        .parse(File("src/main/res/xml/file_paths.xml"))
        .documentElement
    val export = paths.children("cache-path").single { it.getAttribute("name") == "export" }
    assertEquals("export/", export.getAttribute("path"))
  }

  @Test
  fun theCameraPicturesGoThroughAPrivateFileProviderOverTheCacheFolder() {
    val provider = root.children("provider").single()
    assertEquals("androidx.core.content.FileProvider", provider.getAttributeNS(ANDROID, "name"))
    assertEquals("\${applicationId}.files", provider.getAttributeNS(ANDROID, "authorities"))
    assertEquals("false", provider.getAttributeNS(ANDROID, "exported"))
    assertEquals("true", provider.getAttributeNS(ANDROID, "grantUriPermissions"))
    val paths = File("src/main/res/xml/file_paths.xml").readText()
    assertTrue("<cache-path" in paths)
    assertFalse("<root-path" in paths || "<files-path" in paths || "<external" in paths)
  }
}
