package com.ulleo.ucm.viewer

import android.content.Intent
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertTrue
import org.junit.Test

class InstalledUpdateTest {
    @Test fun launchingViewerRemovesInstalledApkAndLeavesAnIncompleteDownloadAlone() = runBlocking {
        val test = InstrumentationRegistry.getInstrumentation()
        val context = test.targetContext
        val directory = File(context.cacheDir, "installer").apply { mkdirs() }
        val installed = File.createTempFile("viewer-", ".apk", directory)
        val partial = File.createTempFile("viewer-", ".apk", directory)
        try {
            File(context.applicationInfo.sourceDir).copyTo(installed, overwrite = true)
            partial.writeText("partial")
            val intent = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            val activity = test.startActivitySync(intent)
            try {
                withTimeout(3000) { while (installed.exists()) delay(20) }
                assertTrue(partial.exists())
            } finally {
                test.runOnMainSync { activity.finish() }
            }
        } finally {
            installed.delete()
            partial.delete()
        }
    }
}
