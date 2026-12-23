package io.github.atqamz.handcompanion

import java.util.concurrent.ConcurrentHashMap
import kotlin.coroutines.CoroutineContext
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.setMain
import kotlinx.coroutines.withTimeout
import org.junit.rules.ExternalResource

@OptIn(ExperimentalCoroutinesApi::class)
class MainRule : ExternalResource() {
  private val jobs = ConcurrentHashMap.newKeySet<Job>()

  private val unconfined =
    object : CoroutineDispatcher() {
      override fun isDispatchNeeded(context: CoroutineContext): Boolean {
        context[Job]?.takeIf { it !== NonCancellable }?.let(jobs::add)
        return false
      }

      override fun dispatch(context: CoroutineContext, block: Runnable) = block.run()
    }

  public override fun before() = Dispatchers.setMain(unconfined)

  public override fun after() {
    try {
      runBlocking {
        withTimeout(10_000) {
          while (jobs.any { !it.isCompleted }) jobs.forEach { it.cancelAndJoin() }
        }
      }
    } finally {
      Dispatchers.resetMain()
    }
  }
}

inline fun onMain(block: () -> Unit) {
  val main = MainRule()
  main.before()
  try {
    block()
  } finally {
    main.after()
  }
}
