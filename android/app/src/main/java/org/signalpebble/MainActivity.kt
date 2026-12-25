package org.signalpebble

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.PowerManager
import android.provider.Settings
import android.view.View
import android.widget.Button
import android.widget.TextView
import android.widget.Toast
import androidx.core.net.toUri
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

class MainActivity : Activity() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private lateinit var link: Link
    private var question: AlertDialog? = null

    override fun onCreate(saved: Bundle?) {
        super.onCreate(saved)
        link = Link(this)
        setContentView(R.layout.main)
        button(R.id.battery).setOnClickListener { askBattery() }
        button(R.id.notifications).setOnClickListener {
            if (Build.VERSION.SDK_INT >= 33) requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        }
        button(R.id.open_watch).setOnClickListener {
            scope.launch {
                val opened = WatchLink(applicationContext).use { it.open() }
                if (!opened) toast(R.string.no_watch)
            }
        }
        button(R.id.disconnect).setOnClickListener {
            link.forget()
            BridgeService.stop(this)
            show()
        }
        scope.launch { BridgeService.state.collect { show() } }
        BridgeService.start(this, check = true)
        if (saved == null) onLink(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        onLink(intent)
    }

    override fun onResume() {
        super.onResume()
        show()
    }

    override fun onDestroy() {
        super.onDestroy()
        question?.dismiss()
        scope.cancel()
    }

    override fun onRequestPermissionsResult(code: Int, permissions: Array<String>, results: IntArray) = show()

    private fun button(id: Int) = findViewById<Button>(id)

    private fun toast(text: Int) = Toast.makeText(this, text, Toast.LENGTH_LONG).show()

    private fun onLink(intent: Intent) {
        val uri = intent.data?.takeIf { it.scheme == "signalpebble" } ?: return
        val server = uri.getQueryParameter("server")?.trimEnd('/') ?: return
        val code = uri.getQueryParameter("code") ?: return
        val host = server.toUri().host ?: return
        if (server.toUri().scheme != "https" && !BuildConfig.DEBUG) return
        // Any web page can open this link, so ask before handing over the watch
        question?.dismiss()
        question = AlertDialog.Builder(this).setMessage(getString(R.string.confirm_link, host))
            .setNegativeButton(R.string.cancel, null)
            .setPositiveButton(R.string.connect) { _, _ -> claim(server, code) }
            .show()
    }

    private fun claim(server: String, code: String) {
        scope.launch {
            try {
                if (link.claim(server, code)) {
                    BridgeService.state.value = Connection.OFFLINE
                    BridgeService.start(this@MainActivity)
                    if (!ignoresBattery()) askBattery()
                } else {
                    toast(R.string.link_failed)
                }
            } catch (_: IOException) {
                toast(R.string.no_server)
            }
            show()
        }
    }

    private fun ignoresBattery() = getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(packageName)

    @SuppressLint("BatteryLife") // a standing connection is what this app is for
    private fun askBattery() = startActivity(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.fromParts("package", packageName, null)))

    private fun show() {
        val linked = link.linked
        findViewById<TextView>(R.id.status).text =
            if (linked) getString(R.string.linked, link.user, link.server?.toUri()?.host) else getString(R.string.not_linked)
        findViewById<TextView>(R.id.connection).text = when {
            BridgeService.state.value == Connection.UNLINKED && !linked -> getString(R.string.unlinked)
            !linked -> ""
            BridgeService.state.value == Connection.ONLINE -> getString(R.string.online)
            else -> getString(R.string.offline)
        }
        val battery = linked && !ignoresBattery()
        val notifications = linked && Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        for ((ids, visible) in listOf(
            listOf(R.id.battery, R.id.battery_why) to battery,
            listOf(R.id.notifications, R.id.notifications_why) to notifications,
            listOf(R.id.open_watch, R.id.disconnect) to linked,
        )) ids.forEach { findViewById<View>(it).visibility = if (visible) View.VISIBLE else View.GONE }
    }
}
