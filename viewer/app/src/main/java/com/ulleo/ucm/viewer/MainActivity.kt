package com.ulleo.ucm.viewer

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.shelf.ShelfScreen
import com.ulleo.ucm.viewer.sync.EhSync
import com.ulleo.ucm.viewer.sync.LocalSyncEntry
import com.ulleo.ucm.viewer.sync.PhoneSyncHost
import com.ulleo.ucm.viewer.sync.SyncEntry

class MainActivity : ComponentActivity() {
    private val model by viewModels<ViewerModel>()
    private var syncOpen by mutableStateOf(false)

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        if (intent.action == EhSync.openAction) syncOpen = true
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        syncOpen = intent.action == EhSync.openAction
        val systemTV = intent.hasCategory(Intent.CATEGORY_LEANBACK_LAUNCHER) ||
            intent.component?.className?.endsWith(".TV") == true ||
            resources.configuration.uiMode and Configuration.UI_MODE_TYPE_MASK == Configuration.UI_MODE_TYPE_TELEVISION ||
            packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
        fun useTV() = when (model.mode) {
            Mode.Auto -> systemTV
            Mode.TV -> true
            Mode.Phone -> false
        }
        // AndroidX also reapplies this style on configuration changes. The app
        // palette can differ from the system theme, e.g. after a rotation.
        val transparent = android.graphics.Color.TRANSPARENT
        val style = SystemBarStyle.auto(transparent, transparent) { useTV() || model.nightMode }
        enableEdgeToEdge(statusBarStyle = style, navigationBarStyle = style)
        if (canReachLan()) model.start()
        setContent {
            val tv = useTV()
            val nightMode = !tv && model.nightMode
            LaunchedEffect(tv, nightMode) {
                val bars = WindowCompat.getInsetsController(window, window.decorView)
                bars.isAppearanceLightStatusBars = !tv && !nightMode
                bars.isAppearanceLightNavigationBars = !tv && !nightMode
                if (tv) bars.hide(WindowInsetsCompat.Type.systemBars())
                else bars.show(WindowInsetsCompat.Type.systemBars())
            }
            ViewerTheme(tv, nightMode) {
                Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)) {
                    val entry = remember(tv) { if (tv) null else SyncEntry(EhSync.get(this@MainActivity)) { syncOpen = true } }
                    CompositionLocalProvider(LocalSyncEntry provides entry) {
                        Viewer(model, tv, syncOpen) { syncOpen = false }
                    }
                }
            }
        }
    }
}

private val television = darkColorScheme(
    primary = Color(0xFF84EBC8), onPrimary = Color(0xFF0D151B),
    background = Color(0xFF0D151B), surface = Color(0xFF192630),
    onBackground = Color(0xFFF5F8FA), onSurface = Color(0xFFF5F8FA),
    surfaceVariant = Color(0xFF1E303B), onSurfaceVariant = Color(0xFFBFD0D8),
)
private val mobile = lightColorScheme(
    primary = Color(0xFF006E60), onPrimary = Color.White,
    primaryContainer = Color(0xFFD9F3EA), onPrimaryContainer = Color(0xFF005448),
    secondary = Color(0xFF42645D), secondaryContainer = Color(0xFFDCECE7),
    onSecondaryContainer = Color(0xFF26483F),
    background = Color(0xFFF6F8F8), surface = Color.White,
    onBackground = Color(0xFF162428), onSurface = Color(0xFF162428),
    surfaceVariant = Color(0xFFEAF0EF), onSurfaceVariant = Color(0xFF506460),
    surfaceContainer = Color(0xFFF0F5F4), surfaceContainerHigh = Color(0xFFEAF0EF),
    surfaceContainerHighest = Color(0xFFE3EBE9),
    outline = Color(0xFF718683), outlineVariant = Color(0xFFD8E3E0),
)

private val mobileNight = darkColorScheme(
    primary = Color(0xFF88CBBD), onPrimary = Color(0xFF123632),
    primaryContainer = Color(0xFF284C4A), onPrimaryContainer = Color(0xFFC3E8E0),
    secondary = Color(0xFFA1C8C3), onSecondary = Color(0xFF1D3638),
    secondaryContainer = Color(0xFF30494C), onSecondaryContainer = Color(0xFFCCE2E0),
    background = Color(0xFF18282D), surface = Color(0xFF213439),
    onBackground = Color(0xFFD6E4E5), onSurface = Color(0xFFD6E4E5),
    surfaceVariant = Color(0xFF2B4045), onSurfaceVariant = Color(0xFFADC1C2),
    surfaceDim = Color(0xFF18282D), surfaceBright = Color(0xFF374E53),
    surfaceContainerLowest = Color(0xFF16252A), surfaceContainerLow = Color(0xFF1E3035),
    surfaceContainer = Color(0xFF23373C), surfaceContainerHigh = Color(0xFF293E43),
    surfaceContainerHighest = Color(0xFF30474C), surfaceTint = Color(0xFF88CBBD),
    outline = Color(0xFF819B9E), outlineVariant = Color(0xFF3C5458),
    error = Color(0xFFE9ACA2), onError = Color(0xFF492724),
)

private val mobileType = Typography(
    headlineSmall = TextStyle(fontSize = 20.sp, lineHeight = 28.sp, fontWeight = FontWeight.Bold),
    titleLarge = TextStyle(fontSize = 18.sp, lineHeight = 26.sp, fontWeight = FontWeight.SemiBold),
    titleMedium = TextStyle(fontSize = 16.sp, lineHeight = 23.sp, fontWeight = FontWeight.SemiBold),
    titleSmall = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.SemiBold),
    bodyLarge = TextStyle(fontSize = 15.sp, lineHeight = 22.sp),
    bodyMedium = TextStyle(fontSize = 14.sp, lineHeight = 20.sp),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 19.sp),
    labelLarge = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    labelMedium = TextStyle(fontSize = 12.sp, lineHeight = 17.sp, fontWeight = FontWeight.Medium),
)

internal val LocalPhoneNight = staticCompositionLocalOf { false }

@Composable
internal fun ViewerTheme(tv: Boolean, nightMode: Boolean = false, content: @Composable () -> Unit) {
    val palette = if (tv) television else if (nightMode) mobileNight else mobile
    MaterialTheme(
        colorScheme = palette,
        typography = if (tv) MaterialTheme.typography else mobileType,
    ) {
        CompositionLocalProvider(LocalPhoneNight provides (!tv && nightMode),
            LocalContentColor provides palette.onBackground, content = content)
    }
}

// Full-screen Compose dialogs own a separate window and system bar appearance.
@Composable
internal fun PhoneDialogBars(darkBackground: Boolean) {
    val view = LocalView.current
    val window = (view.parent as? DialogWindowProvider)?.window ?: return
    LaunchedEffect(window, darkBackground) {
        val bars = WindowCompat.getInsetsController(window, view)
        bars.isAppearanceLightStatusBars = !darkBackground
        bars.isAppearanceLightNavigationBars = !darkBackground
    }
}

@Composable
private fun Viewer(model: ViewerModel, tv: Boolean, syncOpen: Boolean, closeSync: () -> Unit) {
    val context = LocalContext.current
    var permitted by remember { mutableStateOf(context.canReachLan()) }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { permitted = it }
    LifecycleResumeEffect(Unit) {
        permitted = context.canReachLan()
        onPauseOrDispose {}
    }
    LaunchedEffect(permitted) { if (permitted) model.start() }
    if (permitted && !model.checkedLogin) {
        if (!tv) Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp)
        }
        return
    }

    val shelf = model.remote
    if (permitted && shelf != null) key(shelf) {
        ShelfScreen(shelf, tv, model::settings, model.update?.notice, model.cacheSize.bytes(tv), model.prefetchAhead,
            model::toggleNightMode, model::selectPrefetch)
    }
    if (!permitted || model.panel != Panel.Books) {
        val content: @Composable () -> Unit = {
            ConnectionPanel(model, tv, permitted) {
                if (Build.VERSION.SDK_INT >= 37) permission.launch(Manifest.permission.ACCESS_LOCAL_NETWORK)
            }
        }
        if (permitted && shelf != null) {
            Dialog(onDismissRequest = model::back, properties = DialogProperties(
                usePlatformDefaultWidth = false, decorFitsSystemWindows = tv,
            )) {
                if (!tv) PhoneDialogBars(darkBackground = LocalPhoneNight.current)
                content()
            }
        } else {
            BackHandler(permitted && (model.panel in setOf(Panel.Password, Panel.Confirm) ||
                (!tv && model.panel == Panel.Settings) || model.busy)) {
                model.back()
            }
            // Standalone phone settings paint behind the status bar just like the dialog.
            val insets = if (permitted && !tv && model.panel == Panel.Settings) Modifier else Modifier.systemBarsPadding()
            Box(Modifier.fillMaxSize().then(insets).imePadding()) { content() }
        }
    }
    val login = model.login.takeIf { permitted }
    if (!tv) {
        val settings = model.panel == Panel.Settings
        val toShelf = if (settings && shelf != null && permitted && !model.busy) model::back else null
        PhoneSyncHost(login, settings, syncOpen, closeSync, toShelf)
    } else LaunchedEffect(login) {
        // Changing UI mode must not leave a previous phone login active.
        EhSync.current()?.connect(login)
    }
}
