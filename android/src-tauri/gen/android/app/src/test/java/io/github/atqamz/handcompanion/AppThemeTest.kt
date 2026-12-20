package io.github.atqamz.handcompanion

import java.io.File
import javax.xml.parsers.DocumentBuilderFactory
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

private fun themeParent(path: String): String {
  val styles =
    DocumentBuilderFactory.newInstance()
      .newDocumentBuilder()
      .parse(File(path))
      .getElementsByTagName("style")
  assertEquals(1, styles.length)
  return (styles.item(0) as org.w3c.dom.Element).getAttribute("parent")
}

class AppThemeTest {
  @Test
  fun theWindowThemeUsesThePlatformThemeInBothModes() {
    assertEquals("android:Theme.Material.Light.NoActionBar", themeParent("src/main/res/values/themes.xml"))
    assertEquals("android:Theme.Material.NoActionBar", themeParent("src/main/res/values-night/themes.xml"))
  }

  @Test
  fun noUnusedViewOrAndroidTestDependenciesAreDeclared() {
    val gradle = File("build.gradle.kts").readText()
    listOf(
      "androidx.appcompat:appcompat",
      "com.google.android.material:material",
      "androidx.test.ext:junit",
      "androidx.test.espresso:espresso-core"
    ).forEach { assertFalse(it, gradle.contains(it)) }
  }
}
