package io.github.atqamz.handcompanion

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

private val VECTORS =
  Json.parseToJsonElement(File("../../../../../docs/tokens.json").readText())
    .jsonObject
    .getValue("vectors")
    .jsonObject

private fun cases(name: String): JsonArray =
  VECTORS.getValue(name).jsonArray.also { assertTrue("$name has no cases", it.isNotEmpty()) }

private fun JsonObject.text(key: String) = getValue(key).jsonPrimitive.content

class HandWordsTest {
  @Test
  fun stateWordsMatchTheSharedVector() {
    for (case in cases("stateWord")) {
      val c = case.jsonObject
      assertEquals(c.text("in"), c.text("out"), stateWord(c.text("in")))
    }
  }

  @Test
  fun needWordsMatchTheSharedVector() {
    for (case in cases("needWord")) {
      val c = case.jsonObject
      assertEquals(c.text("in"), c.text("out"), needWord(c.text("in")))
    }
  }

  @Test
  fun needRefsMatchTheSharedVector() {
    for (case in cases("needRef")) {
      val c = case.jsonObject
      val given = c.getValue("in").jsonObject.mapValues { it.value.jsonPrimitive.content }
      val need =
        Need(
          kind = "",
          word = "",
          tone = "",
          task = given["task"],
          decision = given["decision"],
          report = given["report"],
          attempt = given["attempt"]
        )
      assertEquals("$given", c.text("out"), needRef(need))
    }
  }

  @Test
  fun tintsMatchTheSharedVector() {
    for (case in cases("tint")) {
      val c = case.jsonObject
      assertEquals(c.text("in"), c.text("out").toInt(), tint(c.text("in")))
    }
  }

  @Test
  fun monogramsMatchTheSharedVector() {
    for (case in cases("monograms")) {
      val c = case.jsonObject
      val fleets =
        c.getValue("in").jsonArray.map { Named(it.jsonObject.text("id"), it.jsonObject.text("name")) }
      val want = c.getValue("out").jsonObject.mapValues { it.value.jsonPrimitive.content }
      assertEquals(c.text("name"), want, monograms(fleets))
    }
  }

  @Test
  fun monogramsDoNotDependOnFleetOrder() {
    for (case in cases("monograms")) {
      val fleets =
        case.jsonObject.getValue("in").jsonArray.map {
          Named(it.jsonObject.text("id"), it.jsonObject.text("name"))
        }
      val distinct = fleets.distinctBy(Named::id)
      if (distinct.size != fleets.size) continue
      assertEquals(case.jsonObject.text("name"), monograms(fleets), monograms(fleets.reversed()))
    }
  }
}
