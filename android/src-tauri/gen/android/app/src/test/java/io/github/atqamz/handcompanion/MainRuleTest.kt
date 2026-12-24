package io.github.atqamz.handcompanion

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.junit.Assert.assertTrue
import org.junit.Test

class MainRuleTest {
  @Test
  fun mainIsResetOnlyAfterTheWorkThatUsedItHasEnded() {
    lateinit var work: Job
    onMain {
      work =
        CoroutineScope(Dispatchers.Main).launch {
          withContext(Dispatchers.IO) { Thread.sleep(200) }
        }
    }
    assertTrue(work.isCompleted)
  }
}
