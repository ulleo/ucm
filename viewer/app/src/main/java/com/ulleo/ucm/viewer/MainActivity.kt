package com.ulleo.ucm.viewer

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.ulleo.ucm.viewer.shelf.ShelfScreen

class MainActivity : ComponentActivity() {
    private val model by viewModels<ViewerModel>()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        if (canReachLan()) model.start()
        val systemTV = intent.hasCategory(Intent.CATEGORY_LEANBACK_LAUNCHER) ||
            intent.component?.className?.endsWith(".TV") == true ||
            resources.configuration.uiMode and Configuration.UI_MODE_TYPE_MASK == Configuration.UI_MODE_TYPE_TELEVISION ||
            packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
        setContent {
            val tv = when (model.mode) {
                Mode.Auto -> systemTV
                Mode.TV -> true
                Mode.Phone -> false
            }
            LaunchedEffect(tv) {
                val bars = WindowCompat.getInsetsController(window, window.decorView)
                bars.isAppearanceLightStatusBars = !tv
                bars.isAppearanceLightNavigationBars = !tv
                if (tv) bars.hide(WindowInsetsCompat.Type.systemBars())
                else bars.show(WindowInsetsCompat.Type.systemBars())
            }
            ViewerTheme(tv) {
                Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)) {
                    Viewer(model, tv)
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

@Composable
internal fun ViewerTheme(tv: Boolean, content: @Composable () -> Unit) {
    MaterialTheme(
        colorScheme = if (tv) television else mobile,
        typography = if (tv) MaterialTheme.typography else mobileType,
        content = content,
    )
}

@Composable
private fun Viewer(model: ViewerModel, tv: Boolean) {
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
        ShelfScreen(shelf, tv, model::settings, model.update?.notice)
    }
    if (!permitted || model.panel != Panel.Books) {
        val content: @Composable () -> Unit = {
            ConnectionPanel(model, tv, permitted) {
                if (Build.VERSION.SDK_INT >= 37) permission.launch(Manifest.permission.ACCESS_LOCAL_NETWORK)
            }
        }
        if (permitted && shelf != null) {
            Dialog(onDismissRequest = model::back, properties = DialogProperties(usePlatformDefaultWidth = false)) {
                content()
            }
        } else {
            BackHandler(permitted && (model.panel in setOf(Panel.Password, Panel.Confirm) ||
                (!tv && model.panel == Panel.Settings) || model.busy)) {
                model.back()
            }
            Box(Modifier.fillMaxSize().systemBarsPadding().imePadding()) { content() }
        }
    }
}
