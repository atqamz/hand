package io.github.atqamz.handcompanion

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.webkit.MimeTypeMap
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

private const val ASKED = "notification-permission-asked"
private const val REFUSED_MILLIS = 4_000L
private const val DAY_MILLIS = 24 * 60 * 60 * 1000L
private const val NO_CAMERA_APP = "No camera app found."
private const val NO_LINK_APP = "No app on this phone can open this link."
private const val NO_FILE_APP = "No app on this phone can open this file."
private const val NO_SHARE_APP = "No app on this phone can share this file."
private const val PATH_COPIED = "The path was copied."
private const val PATH_COPY_FAILED = "The path could not be copied."
private const val FILE_SAVED = "Saved to phone."
private const val CAMERA_OFF = "Camera is off for Hand. Allow it in the phone's settings."

@Composable
internal fun StartFailure(message: String) {
  Column(Modifier.fillMaxSize().safeDrawingPadding().padding(24.dp)) {
    Text("Hand can't start", style = type.headlineSmall)
    Text(message, Modifier.padding(top = 12.dp), style = type.bodyMedium)
  }
}

class HandActivity : ComponentActivity() {
  private var incoming by mutableStateOf<String?>(null)
  private var shared by mutableStateOf<Shared<Uri>?>(null)
  private var asking = false

  private val model by viewModels<FleetsModel> {
    viewModelFactory {
      initializer {
        FleetsModel(
          CoreTransport,
          { phoneInfo(Core.phone()) },
          Core::unsaved,
          forgetter = Core::forget,
          hostForgetter = Core::forgetHost,
          signer = { signOutResult(Core.signOutHost(it)) },
          dropped = { clearFleetDrafts(applicationContext.getSharedPreferences("drafts", MODE_PRIVATE), it) },
          checks = {
            AlertChecks(parseChecks(Core.checks()), AlertService.since, System.currentTimeMillis())
          }
        )
      }
    }
  }

  private val pair by viewModels<PairModel> {
    viewModelFactory {
      initializer {
        PairModel(CorePairing, Build.MODEL, { endpoint ->
          heldHostName(phoneInfo(Core.phone()), endpoint)
        })
      }
    }
  }

  private val notificationPermission =
    registerForActivityResult(ActivityResultContracts.RequestPermission()) {
      asking = false
      getPreferences(MODE_PRIVATE).edit().putBoolean(ASKED, true).apply()
      checkAlerts()
    }

  private fun take(intent: Intent) {
    readShare(intent)?.let {
      shared = it
      setIntent(Intent())
      return
    }
    incoming = incomingLink(intent.action, intent.data?.toString()) ?: return
    setIntent(Intent())
  }

  private fun notificationSettings() =
    startActivity(
      Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
    )

  private fun checkAlerts() {
    if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) return
    lifecycleScope.launch {
      val paired = withContext(Dispatchers.IO) { Core.paired() }
      if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) return@launch
      val allowed =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU ||
          ContextCompat.checkSelfPermission(this@HandActivity, Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
      val step = alertStep(paired, allowed, getPreferences(MODE_PRIVATE).getBoolean(ASKED, false))
      model.alerts(step == AlertStep.Off)
      when (step) {
        AlertStep.Start -> AlertService.start(this@HandActivity)
        AlertStep.Ask ->
          if (!asking) {
            asking = true
            notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
          }
        else -> Unit
      }
    }
  }

  override fun onResume() {
    super.onResume()
    lifecycleScope.launch { withContext(Dispatchers.IO) { Core.resume() } }
    checkAlerts()
  }

  override fun onNewIntent(intent: Intent) {
    super.onNewIntent(intent)
    take(intent)
  }

  private fun fleetModel(id: String): FleetModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer {
          FleetModel(
            id,
            model.state.value.rows.firstOrNull { it.id == id }?.name,
            CoreTransport,
            { model.state.value.hostOf(id)?.name },
            tray = Notifier.tray(applicationContext)
          )
        }
      }
    )[id, FleetModel::class.java]

  private fun choiceModel(fleet: String, ref: String): DecisionModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer {
          val owner = fleetModel(fleet)
          DecisionModel(
            fleet,
            ref,
            CoreTransport,
            PrefsDrafts(applicationContext.getSharedPreferences("drafts", MODE_PRIVATE)),
            onWarn = { owner.warn(ref, it) }
          )
        }
      }
    )["$fleet/$ref", DecisionModel::class.java]

  @Composable
  private fun rememberAttachActions(
    files: Boolean,
    onPicks: (List<Pick>) -> Unit,
    onProblem: (String) -> Unit
  ): AttachActions {
    val resolver = contentResolver
    val taken = { uris: List<Uri> -> onPicks(uris.map { uri -> { picked(resolver, uri) } }) }
    val photos =
      rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(MAX_ATTACHED)) { taken(it) }
    val documents =
      rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { taken(it) }
    var shot by rememberSaveable { mutableStateOf<Uri?>(null) }
    val camera =
      rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { done ->
        val uri = shot
        shot = null
        if (uri != null) {
          val file = File(File(cacheDir, "camera"), uri.lastPathSegment.orEmpty())
          if (done) {
            onPicks(
              listOf({
                val one = picked(resolver, uri)
                Picked(one.name, one.size) { try { one.read() } finally { file.delete() } }
              })
            )
          } else {
            file.delete()
          }
        }
      }
    val shoot = {
      val folder = File(cacheDir, "camera").apply { mkdirs() }
      folder.listFiles()?.forEach { if (System.currentTimeMillis() - it.lastModified() > DAY_MILLIS) it.delete() }
      val name = "photo-" + SimpleDateFormat("yyyyMMdd-HHmmss", Locale.US).format(Date()) + ".jpg"
      val uri = FileProvider.getUriForFile(this, "$packageName.files", File(folder, name))
      shot = uri
      try {
        camera.launch(uri)
      } catch (_: ActivityNotFoundException) {
        shot = null
        onProblem(NO_CAMERA_APP)
      }
    }
    val permission =
      rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) shoot() else onProblem(CAMERA_OFF)
      }
    val hasCamera = packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)
    return AttachActions(
      photos = { photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
      camera =
        if (!hasCamera) null
        else {
          {
            if (ContextCompat.checkSelfPermission(this, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
              shoot()
            } else {
              permission.launch(Manifest.permission.CAMERA)
            }
          }
        },
      files = if (files) ({ documents.launch(arrayOf("*/*")) }) else null
    )
  }

  @Composable
  private fun Choice(
    fleet: String,
    ref: String,
    onTarget: (ThreadTarget) -> Unit,
    act: (() -> Unit) -> Unit,
    onOpen: (() -> Unit)?
  ) {
    val model = remember(fleet, ref) { choiceModel(fleet, ref) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.reload() }
    val pictures =
      PictureAttach(rememberAttachActions(false, model::attach, model::attachProblem), model::detach)
    ChoiceForm(ref, state, model::pick, model::edit, { act { model.send() } }, model::reload, fleet, onTarget, pictures, onOpen)
  }

  @Composable
  private fun Decision(
    fleet: String,
    ref: String,
    onTarget: (ThreadTarget) -> Unit,
    onBack: () -> Unit,
    onAsk: (String) -> Unit,
    bar: @Composable (String, Boolean, Boolean) -> Unit
  ) {
    val owner = remember(fleet) { fleetModel(fleet) }
    val model = remember(fleet, ref) { choiceModel(fleet, ref) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.reload() }
    val pictures =
      PictureAttach(rememberAttachActions(false, model::attach, model::attachProblem), model::detach)
    DecisionScreen(
      ref,
      state,
      onBack,
      model::pick,
      model::edit,
      model::send,
      model::reload,
      fleet,
      onTarget,
      pictures,
      { owner.landed { onAsk(aboutLine(ref)) } }
    ) {
      bar(ref, state.detail?.decision?.status == "open", state.answered)
    }
  }

  private fun taskModel(fleet: String, ref: String): TaskModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { TaskModel(fleet, ref, CoreTransport) }
      }
    )["$fleet/$ref", TaskModel::class.java]

  private fun skillsModel(fleet: String): SkillsModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { SkillsModel(fleet, CoreTransport) }
      }
    )["skills:$fleet", SkillsModel::class.java]

  @Composable
  private fun Skills(fleet: String, onBack: () -> Unit) {
    val model = remember(fleet) { skillsModel(fleet) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.reload() }
    SkillsScreen(state, onBack, model::reload) { model.sync(it.scope, it.project) }
  }

  private fun gcModel(fleet: String): GcModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { GcModel(fleet, CoreTransport) }
      }
    )["gc:$fleet", GcModel::class.java]

  @Composable
  private fun OldFiles(
    fleet: String,
    act: (() -> Unit) -> Unit,
    onChat: () -> Unit,
    onDone: suspend () -> Unit
  ) {
    val model = remember(fleet) { gcModel(fleet) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.reload() }
    OldFilesBody(
      state,
      model::toggle,
      { act(model::ask) },
      model::cancel,
      { act { model.delete(onDone) } },
      model::reload,
      onChat
    )
  }

  private fun alertsModel(fleet: String): AlertsModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { AlertsModel(fleet, CoreTransport) }
      }
    )["alerts:$fleet", AlertsModel::class.java]

  @Composable
  private fun Alerts(fleet: String, onBack: () -> Unit, onOpen: (AlertOpens) -> Unit) {
    val model = remember(fleet) { alertsModel(fleet) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.reload() }
    AlertsScreen(state, onBack, model::reload, onOpen)
  }

  private fun modelsModel(fleet: String): ModelsModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { ModelsModel(fleet, CoreTransport) }
      }
    )["$fleet/models", ModelsModel::class.java]

  private fun taskSearchModel(fleet: String): TaskSearchModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { TaskSearchModel(fleet, CoreTransport) }
      }
    )["$fleet/task-search", TaskSearchModel::class.java]

  private fun attemptModel(fleet: String, ref: String): AttemptModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { AttemptModel(fleet, ref, CoreTransport) }
      }
    )["$fleet/$ref", AttemptModel::class.java]

  private fun reportModel(fleet: String, ref: String): ReportModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { ReportModel(fleet, ref, CoreTransport) }
      }
    )["$fleet/$ref", ReportModel::class.java]

  private fun chatModel(fleet: String): ChatModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer {
          ChatModel(
            fleet,
            CoreTransport,
            PrefsComposerDrafts(applicationContext.getSharedPreferences("drafts", MODE_PRIVATE))
          )
        }
      }
    )["$fleet/chat", ChatModel::class.java]

  private fun docMime(node: DocNode): String {
    val ext = node.name.substringAfterLast('.', "").lowercase(Locale.ROOT)
    val known = if (ext.isEmpty()) null else MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)
    if (known != null) return known
    return when (node.kind) {
      "image" -> "image/*"
      "svg" -> "image/svg+xml"
      "video" -> "video/*"
      "audio" -> "audio/*"
      "pdf" -> "application/pdf"
      "html" -> "text/html"
      "markdown", "text", "csv", "tsv" -> "text/plain"
      else -> "application/octet-stream"
    }
  }

  private fun docModel(fleet: String, path: String): DocModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer {
          DocModel(
            fleet,
            path,
            CoreTransport,
            pdfOpener = PlatformPdf(File(cacheDir, "doc")),
            focus = PlatformAudioFocus(applicationContext)
          )
        }
      }
    )["doc:$fleet:$path", DocModel::class.java]

  private fun historyModel(fleet: String): HistoryModel =
    ViewModelProvider(
      this,
      viewModelFactory {
        initializer { HistoryModel(fleet, CoreTransport) }
      }
    )["history:$fleet", HistoryModel::class.java]

  @Composable
  private fun Chat(
    fleet: String,
    hint: String,
    hintBlocked: Boolean,
    head: ChatHead,
    onTarget: (ThreadTarget) -> Unit,
    onHint: () -> Unit,
    onSearch: () -> Unit,
    models: ModelsUi,
    onControl: (HeadControl) -> Unit
  ) {
    val model = remember(fleet) { chatModel(fleet) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) {
      lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { model.run() }
    }
    val actions = rememberAttachActions(true, model::attach, model::attachProblem)
    ChatScreen(
      fleet,
      state,
      model::loadOlder,
      model::retry,
      model::retryOlder,
      model::scrolled,
      onTarget,
      hint = hint,
      hintBlocked = hintBlocked,
      onHint = onHint,
      onEdit = model::edit,
      onSend = model::send,
      onAttach = actions,
      onDetach = model::detach,
      head = head,
      onControl = onControl,
      onSearch = onSearch,
      onRetryReveal = model::retryReveal,
      models = models
    )
  }

  @Composable
  private fun History(
    fleet: String,
    onBack: () -> Unit,
    onTarget: (ThreadTarget) -> Unit,
    onShow: () -> Unit
  ) {
    val model = remember(fleet) { historyModel(fleet) }
    val chat = remember(fleet) { chatModel(fleet) }
    val state by model.state.collectAsStateWithLifecycle()
    BackHandler { if (state.open != null) model.close() else onBack() }
    HistoryScreen(
      state,
      onBack,
      model::edit,
      model::search,
      model::retry,
      model::more,
      model::open,
      model::close,
      model::retryOpen,
      { hit ->
        chat.reveal(hit.ref, hit.at, state.open?.entry?.text ?: hit.text)
        onShow()
      },
      onTarget
    )
  }

  @Composable
  private fun Doc(
    fleet: String,
    path: String,
    onBack: () -> Unit,
    onTarget: (ThreadTarget) -> Unit,
    onMessage: (String) -> Unit
  ) {
    val model = remember(fleet, path) { docModel(fleet, path) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) { model.load() }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { model.release() }
    val scope = rememberCoroutineScope()
    val say = rememberUpdatedState(onMessage)
    val saveMime = state.node?.let(::docMime) ?: "application/octet-stream"
    val createDoc = remember(saveMime) { ActivityResultContracts.CreateDocument(saveMime) }
    val saveToPhone =
      rememberLauncherForActivityResult(createDoc) { uri ->
        if (uri != null) {
          scope.launch {
            var saved = false
            try {
              val problem =
                withContext(Dispatchers.IO) {
                  val out =
                    try {
                      contentResolver.openOutputStream(uri, "w")
                    } catch (_: Exception) {
                      null
                    }
                  if (out == null) "The file could not be saved."
                  else
                    try {
                      out.use { model.copyTo(it) }
                    } catch (stop: kotlinx.coroutines.CancellationException) {
                      throw stop
                    } catch (_: Exception) {
                      "The file could not be saved."
                    }
                }
              if (problem == null) {
                saved = true
                say.value(FILE_SAVED)
              } else say.value(problem)
            } finally {
              if (!saved) {
                withContext(Dispatchers.IO + kotlinx.coroutines.NonCancellable) {
                  runCatching { contentResolver.delete(uri, null, null) }
                }
              }
            }
          }
        }
      }
    fun exportFile(node: DocNode, done: (File, String) -> Unit) {
      val root = File(cacheDir, "export")
      val file = DocExports.fileFor(root, fleet, path, node.name)
      scope.launch {
        var problem: String? = null
        try {
          problem =
            withContext(Dispatchers.IO) {
              DocExports.sweep(root, keep = file, now = System.currentTimeMillis())
              file.parentFile?.mkdirs()
              val out = file.outputStream()
              val answer = out.use { model.copyTo(it) }
              if (answer != null) file.delete()
              answer
            }
        } catch (stop: kotlinx.coroutines.CancellationException) {
          withContext(Dispatchers.IO + kotlinx.coroutines.NonCancellable) {
            runCatching { file.delete() }
          }
          throw stop
        } catch (_: Exception) {
          withContext(Dispatchers.IO) { runCatching { file.delete() } }
          problem = "The file could not be copied."
        }
        if (problem != null) say.value(problem)
        else done(file, docMime(node))
      }
    }
    val openWith: () -> Unit = {
      model.state.value.node?.let { node ->
        exportFile(node) { file, mime ->
          val uri = FileProvider.getUriForFile(this@HandActivity, "$packageName.files", file)
          val intent =
            Intent(Intent.ACTION_VIEW)
              .setDataAndType(uri, mime)
              .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
          intent.clipData = ClipData.newRawUri(node.name, uri)
          if (intent.resolveActivity(packageManager) == null) say.value(NO_FILE_APP)
          else
            try {
              startActivity(Intent.createChooser(intent, "Open with"))
            } catch (_: ActivityNotFoundException) {
              say.value(NO_FILE_APP)
            }
        }
      }
    }
    val shareFile: () -> Unit = {
      model.state.value.node?.let { node ->
        exportFile(node) { file, mime ->
          val uri = FileProvider.getUriForFile(this@HandActivity, "$packageName.files", file)
          val intent =
            Intent(Intent.ACTION_SEND)
              .setType(mime)
              .putExtra(Intent.EXTRA_STREAM, uri)
              .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
          intent.clipData = ClipData.newRawUri(node.name, uri)
          if (intent.resolveActivity(packageManager) == null) say.value(NO_SHARE_APP)
          else
            try {
              startActivity(Intent.createChooser(intent, "Share ${node.name}"))
            } catch (_: ActivityNotFoundException) {
              say.value(NO_SHARE_APP)
            }
        }
      }
    }
    val save: () -> Unit = {
      val node = model.state.value.node
      if (node != null) saveToPhone.launch(node.name.ifBlank { "file" })
    }
    val copyPath: () -> Unit = {
      val clipboard = getSystemService(ClipboardManager::class.java)
      if (clipboard == null) say.value(PATH_COPY_FAILED)
      else {
        clipboard.setPrimaryClip(ClipData.newPlainText("path", path))
        say.value(PATH_COPIED)
      }
    }
    val tools =
      remember(model) {
        DocTools(
          model::find,
          model::step,
          model::closeFind,
          model::goTo,
          model::earlier,
          model::toggleWrap,
          model::contents,
          model::play,
          model::pause,
          model::seek,
          model::tick,
          model::render,
          toggle = model::toggleRendered,
          gone = model::viewGone,
          leave = model::release,
          video = { playing, modifier -> VideoSurface(playing, model::surface, modifier) },
          html = { page, gone, modifier -> HtmlPreview(page, gone, modifier) },
          openWith = openWith,
          save = save,
          share = shareFile,
          copyPath = copyPath,
          mute = model::toggleMute,
          fullScreen = model::toggleFullscreen
        )
      }
    DocScreen(fleet, path, state, onBack, model::retry, model::more, model::page, onTarget, tools)
  }

  @Composable
  private fun Attempt(
    fleet: String,
    ref: String,
    onBack: () -> Unit,
    onTarget: (ThreadTarget) -> Unit,
    onAsk: (String) -> Unit
  ) {
    val owner = remember(fleet) { fleetModel(fleet) }
    val model = remember(fleet, ref) { attemptModel(fleet, ref) }
    val state by model.state.collectAsStateWithLifecycle()
    Secure()
    DisposableEffect(model) { onDispose(model::close) }
    LaunchedEffect(model) {
      lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { model.run() }
    }
    AttemptScreen(
      fleet,
      ref,
      state,
      model::toggleBrief,
      onBack,
      model::retry,
      { report -> owner.landed { model.markRead(report) } },
      onTarget,
      KeptActions(
        { owner.landed { model.armDiscard() } },
        { owner.landed { model.keepChanges() } },
        { discard -> owner.landed { model.clean(discard) } },
        { line -> owner.landed { onAsk(line) } }
      )
    ) { owner.landed { onAsk(aboutLine(ref)) } }
  }

  @Composable
  private fun Report(
    fleet: String,
    ref: String,
    onBack: () -> Unit,
    onTarget: (ThreadTarget) -> Unit,
    onAsk: (String) -> Unit,
    bar: @Composable (String, Boolean, Boolean) -> Unit
  ) {
    val owner = remember(fleet) { fleetModel(fleet) }
    val model = remember(fleet, ref) { reportModel(fleet, ref) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) {
      lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { model.run() }
    }
    ReportScreen(
      fleet,
      ref,
      state,
      onBack,
      model::retry,
      { owner.landed { model.markRead() } },
      onTarget,
      { owner.landed { onAsk(aboutLine(ref)) } }
    ) {
      val acked = state.detail?.report?.ackedAt
      bar(ref, acked?.isEmpty() == true, !acked.isNullOrEmpty())
    }
  }

  @Composable
  private fun Task(
    fleet: String,
    ref: String,
    onBack: () -> Unit,
    onTarget: (ThreadTarget) -> Unit,
    onAsk: (String) -> Unit
  ) {
    val owner = remember(fleet) { fleetModel(fleet) }
    val model = remember(fleet, ref) { taskModel(fleet, ref) }
    val state by model.state.collectAsStateWithLifecycle()
    LaunchedEffect(model) {
      model.appear()
      lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { model.run() }
    }
    TaskScreen(fleet, ref, state, onBack, model::retry, model::markRead, onTarget, model::toggleHistory) {
      owner.landed { onAsk(aboutLine(ref)) }
    }
  }

  override fun onCreate(savedInstanceState: Bundle?) {
    enableEdgeToEdge()
    super.onCreate(savedInstanceState)
    val failure = Core.start(applicationContext)
    if (failure != null) {
      setContent { HandTheme { StartFailure(failure) } }
      return
    }
    if (savedInstanceState == null) take(intent)
    setContent {
      HandTheme {
        var open by rememberSaveable { mutableStateOf<String?>(null) }
        var pages by rememberSaveable { mutableStateOf("") }
        var phone by rememberSaveable { mutableStateOf(false) }
        var skills by rememberSaveable { mutableStateOf<String?>(null) }
        var history by rememberSaveable { mutableStateOf<String?>(null) }
        var alerts by rememberSaveable { mutableStateOf<String?>(null) }
        val holder = rememberSaveableStateHolder()
        var adding by rememberSaveable { mutableStateOf(false) }
        var scanning by remember { mutableStateOf(false) }
        val pairing by pair.state.collectAsStateWithLifecycle()
        val listed by model.state.collectAsStateWithLifecycle()
        LaunchedEffect(listed.notice, listed.failure) {
          if (listed.notice == FORGET_FAILED || listed.failure?.sentence == FORGET_FAILED) checkAlerts()
        }
        var refused by remember { mutableStateOf<String?>(null) }
        LaunchedEffect(refused) {
          if (refused != null) {
            delay(REFUSED_MILLIS)
            refused = null
          }
        }
        val fleet = open?.let(::fleetModel)
        LaunchedEffect(open) {
          lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            if (fleet != null) fleet.run() else model.poll()
          }
        }
        val reveal = { id: String, tab: Tab? ->
          adding = false
          scanning = false
          pages = ""
          skills = null
          history = null
          alerts = null
          phone = false
          tab?.let { fleetModel(id).arrive(it) }
          open = id
        }
        val browse = { url: String ->
          try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
          } catch (_: ActivityNotFoundException) {
            refused = NO_LINK_APP
          }
        }
        val sharing = shared
        val plan = if (sharing == null) SharePlan.Wait else sharePlan(listed)
        val deliver = { id: String ->
          shared = null
          sharing?.let { item ->
            chatModel(id).receive(item.text, item.streams.map { uri -> { picked(contentResolver, uri) } })
          }
          reveal(id, Tab.Chat)
        }
        LaunchedEffect(sharing, plan, pairing.confirm != null) {
          if (sharing == null) return@LaunchedEffect
          when {
            plan is SharePlan.Nowhere -> {
              shared = null
              refused = SHARE_NO_FLEET
            }
            (plan is SharePlan.To || plan is SharePlan.Ask) && pair.state.value.confirm != null -> {
              shared = null
              refused = PAIRING_PENDING
            }
            plan is SharePlan.To -> deliver(plan.fleet)
          }
        }
        LaunchedEffect(incoming, pairing.busy, pairing.done) {
          val text = incoming
          if (text == null || pairing.busy || pairing.done) return@LaunchedEffect
          incoming = null
          val to = withContext(Dispatchers.IO) { landing(text, Core::open) }
          if (to !is Landing.Pairing && pair.state.value.confirm != null) {
            refused = PAIRING_PENDING
            return@LaunchedEffect
          }
          val show = { id: String -> reveal(id, to.tab()) }
          model.say(null)
          when (to) {
            is Landing.Pairing -> {
              open = null
              pages = ""
              scanning = false
              phone = false
              adding = true
              pair.offer(to.link)
            }
            Landing.Phone -> {
              open = null
              pages = ""
              scanning = false
              adding = false
              phone = true
            }
            is Landing.Decision -> {
              show(to.fleet)
              pages = openPage(pages, refTarget(to.ref))
            }
            is Landing.Fleet -> show(to.fleet)
            is Landing.Thread -> {
              show(to.fleet)
              pages = to.stack()
            }
            is Landing.Unshown -> {
              show(to.fleet)
              refused = notShown(to.what)
            }
            is Landing.Refused -> refused = to.message
          }
        }
        LaunchedEffect(pairing.done) {
          if (pairing.done) {
            adding = false
            pair.finish()
            model.retry()
            checkAlerts()
          }
        }
        Box(Modifier.fillMaxSize()) {
          if (sharing != null && plan is SharePlan.Ask) {
            BackHandler { shared = null }
            ShareScreen(
              shareSummary(sharing.streams.size, sharing.text.isNotEmpty()),
              sharableFleets(listed),
              { id -> if (pair.state.value.confirm != null) {
                shared = null
                refused = PAIRING_PENDING
              } else deliver(id) },
              { shared = null }
            )
          } else if (adding) {
            Secure()
            val leave = {
              pair.cancel()
              adding = false
            }
            BackHandler {
              when {
                pairing.busy -> Unit
                scanning -> scanning = false
                pairing.confirm != null -> pair.cancel()
                else -> leave()
              }
            }
            when {
              scanning ->
                Scanner(
                  { scanning = false; pair.offer(it) },
                  { scanning = false },
                  { scanning = false }
                )
              pairing.confirm != null -> ConfirmScreen(pairing, pair::rename, pair::pair, pair::cancel)
              else ->
                AddFleetScreen(pairing, pair::edit, { scanning = true }, { pair.offer(pairing.link) }, leave)
            }
          } else if (fleet == null && phone) {
            val state by model.state.collectAsStateWithLifecycle()
            val leave = {
              model.ask(null)
              phone = false
            }
            BackHandler(onBack = leave)
            LaunchedEffect(state.phone != null) {
              if (state.phone != null) model.checkApp()
            }
            ThisPhoneScreen(
              thisPhone(state, BuildConfig.VERSION_NAME),
              leave,
              model::ask,
              {
                val leaves = state.hosts.size <= 1 || state.asking?.endpoint == null
                model.signOut { if (leaves) phone = false }
              },
              {
                val leaves = state.hosts.size <= 1 || state.asking?.endpoint == null
                model.forget()
                if (leaves) phone = false
              },
              { notificationSettings() },
              browse
            )
          } else if (fleet == null) {
            val state by model.state.collectAsStateWithLifecycle()
            FleetsScreen(
              state,
              model::retry,
              {
                model.say(null)
                adding = true
              },
              {
                model.say(null)
                pages = ""
                skills = null
                history = null
                alerts = null
                open = it
              },
              model::ask,
              model::forget,
              { notificationSettings() },
              {
                model.say(null)
                phone = true
              }
            )
          } else {
            val state by fleet.state.collectAsStateWithLifecycle()
            LaunchedEffect(state.deadline) {
              if (state.deadline == null) return@LaunchedEffect
              while (true) {
                delay(1_000)
                fleet.tick()
              }
            }
            val top = currentTask(pages)
            val target: (ThreadTarget) -> Unit = { to ->
              if (to is ThreadTarget.Browser) browse(to.url) else pages = openPage(pages, to)
            }
            val back = { pages = popTask(pages) }
            val needs = {
              pages = ""
              history = null
              alerts = null
              skills = null
            }
            val next: (Entry) -> Unit = { entry ->
              if (entry.expands) needs()
              pages = fleet.next(entry, pages)
            }
            val bar: @Composable (String, Boolean, Boolean) -> Unit = { ref, unsettled, settled ->
              PageNextBar(
                unsettled,
                settled,
                state.offer { it.need.names(ref) },
                {
                  needs()
                  fleet.showRows()
                },
                next
              )
            }
            val ask = { line: String ->
              val id = open.orEmpty()
              chatModel(id).append(line)
              reveal(id, Tab.Chat)
            }
            if (top != null) {
              BackHandler(
                onBack = {
                  val page = pageTarget(top)
                  val doc = if (page is ThreadTarget.Doc) docModel(open.orEmpty(), page.path) else null
                  if (doc != null && doc.state.value.audio?.fullscreen == true) doc.toggleFullscreen() else back()
                }
              )
              holder.SaveableStateProvider("page:$open:$top") {
                when (val page = pageTarget(top)) {
                  is ThreadTarget.Doc -> Doc(open.orEmpty(), page.path, back, target) { refused = it }
                  is ThreadTarget.Decision -> Decision(open.orEmpty(), page.ref, target, back, ask, bar)
                  is ThreadTarget.Report -> Report(open.orEmpty(), page.ref, back, target, ask, bar)
                  is ThreadTarget.Attempt -> Attempt(open.orEmpty(), page.ref, back, target, ask)
                  is ThreadTarget.Task -> Task(open.orEmpty(), page.ref, back, target, ask)
                  is ThreadTarget.Browser, ThreadTarget.None -> Unit
                }
              }
            } else if (history == open) {
              holder.SaveableStateProvider("history:$open") {
                History(open.orEmpty(), { history = null }, target) { history = null }
              }
            } else if (alerts == open) {
              BackHandler { alerts = null }
              holder.SaveableStateProvider("alerts:$open") {
                Alerts(open.orEmpty(), { alerts = null }) {
                  when (it) {
                    is AlertOpens.Page -> target(it.target)
                    AlertOpens.Needs -> reveal(open.orEmpty(), Tab.Needs)
                  }
                }
              }
            } else if (skills == open) {
              BackHandler { skills = null }
              holder.SaveableStateProvider("skills:$open") {
                Skills(open.orEmpty()) { skills = null }
              }
            } else {
              BackHandler { open = null }
              LaunchedEffect(fleet) { fleet.appear() }
              val taskSearch = remember(open) { taskSearchModel(open.orEmpty()) }
              val found by taskSearch.state.collectAsStateWithLifecycle()
              LaunchedEffect(taskSearch, state.tab) {
                if (state.tab == Tab.Tasks) {
                  taskSearch.open()
                  lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) { taskSearch.watch() }
                }
              }
              val searchUi =
                TaskSearchUi(
                  found,
                  { v -> taskSearch.edit { it.copy(q = v) } },
                  { v -> taskSearch.edit { it.copy(status = v) } },
                  { v -> taskSearch.edit { it.copy(project = v) } },
                  { v -> taskSearch.edit { it.copy(since = v) } },
                  { v -> taskSearch.edit { it.copy(until = v) } },
                  taskSearch::search,
                  taskSearch::clear,
                  taskSearch::page,
                  taskSearch::retry
                )
              val models = remember(open) { modelsModel(open.orEmpty()) }
              val modelsState by models.state.collectAsStateWithLifecycle()
              LaunchedEffect(models, state.supervisor?.ref, state.supervisor?.model) { models.load() }
              val modelsUi =
                ModelsUi(
                  modelsState,
                  { name -> models.pick(name, state.supervisor?.ref) { fleet.refresh() } },
                  models::reload
                )
              var startAccount by remember(open) { mutableStateOf<String?>(null) }
              val offeredAccounts = modelsState.accounts
              val onControl = { control: HeadControl ->
                when (control) {
                  HeadControl.Interrupt -> fleet.interrupt()
                  HeadControl.Stop -> fleet.stop()
                  HeadControl.Resume -> fleet.resume()
                  HeadControl.Start ->
                    if (offeredAccounts.isEmpty()) {
                      fleet.start()
                    } else {
                      startAccount = offeredAccounts.first()
                    }
                }
              }
              holder.SaveableStateProvider("fleet:$open") {
                Box(Modifier.fillMaxSize()) {
                  FleetScreen(
                    open.orEmpty(),
                    state,
                    { open = null },
                    fleet::retry,
                    { tab ->
                      fleet.select(tab)
                      if (tab == Tab.Tasks) fleet.openTasks()
                    },
                    fleet::toggle,
                    { pages = openPage(pages, refTarget(it)) },
                    { refused = it },
                    { pages = openPage(pages, refTarget(it)) },
                    fleet::showAll,
                    fleet::press,
                    fleet::force,
                    { pages = openPage(pages, refTarget(it)) },
                    chat = {
                      Chat(
                        open.orEmpty(),
                        state.hint,
                        state.hintBlocked,
                        state.head(),
                        target,
                        { fleet.select(Tab.Needs) },
                        { history = open },
                        modelsUi
                      ) { control -> onControl(control) }
                    },
                    choice = { ref -> Choice(open.orEmpty(), ref, target, fleet::act) { target(ThreadTarget.Decision(ref)) } },
                    onSkills = { skills = open },
                    onAlerts = { alerts = open },
                    search = searchUi,
                    onStep = fleet::step,
                    onControl = onControl,
                    onCloseWarning = fleet::closeWarning,
                    act = fleet::act,
                    onSupervisor = fleet::onSupervisor,
                    onNext = next,
                    oldFiles = { OldFiles(open.orEmpty(), fleet::act, { fleet.select(Tab.Chat) }) { fleet.refresh() } }
                  )
                  startAccount?.let { selected ->
                    StartAccountDialog(
                      offeredAccounts,
                      selected,
                      { startAccount = it },
                      {
                        val account = offeredStartAccount(modelsState, startAccount)
                        startAccount = null
                        fleet.start(account)
                      },
                      { startAccount = null }
                    )
                  }
                }
              }
            }
          }
          val tabs = fleet != null && currentTask(pages) == null && skills != open && history != open && alerts != open
          refused?.let {
            Refusal(it, tabs)
          }
        }
      }
    }
  }
}
