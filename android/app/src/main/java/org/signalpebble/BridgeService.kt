package org.signalpebble

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject

enum class Connection { OFFLINE, ONLINE, UNLINKED }

/** Keeps one connection to the bridge and brings new messages to the watch. Everything runs on the main thread. */
class BridgeService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private lateinit var link: Link
    private lateinit var notifier: Notifier
    private lateinit var watch: WatchLink
    private lateinit var wake: PowerManager.WakeLock
    private var socket: WebSocket? = null
    private var retry: Job? = null
    private var tries = 0
    private var heard = 0L
    private var newest: Incoming? = null
    private var delivery: Job? = null
    private var network: Network? = null

    private val networks = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(now: Network) {
            scope.launch {
                // Moving from Wi-Fi to mobile leaves the old connection dead without notice
                val moved = network != null && network != now
                network = now
                if (link.linked && (moved || socket == null)) connect()
            }
        }
    }

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        link = Link(this)
        notifier = Notifier(this)
        watch = WatchLink(this)
        wake = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "signalpebble:message")
        val type = if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_REMOTE_MESSAGING else 0
        ServiceCompat.startForeground(this, 1, notifier.service(), type)
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networks)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (!link.linked) {
            stopSelf()
            return START_NOT_STICKY
        }
        val silent = SystemClock.elapsedRealtime() - heard > CHECK_MS
        if (socket == null || silent || intent?.getBooleanExtra(CHECK, false) != true) connect()
        WakeReceiver.schedule(this)
        return START_STICKY
    }

    override fun onDestroy() {
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networks)
        socket?.cancel()
        socket = null
        scope.cancel()
        watch.close()
        if (state.value == Connection.ONLINE) state.value = Connection.OFFLINE
    }

    private fun connect() {
        retry?.cancel()
        socket?.cancel()
        wake.acquire(15_000)
        heard = SystemClock.elapsedRealtime()
        val request = Request.Builder().url(link.server + "/api/ws").build()
        socket = http.newWebSocket(request, Listener())
    }

    private inner class Listener : WebSocketListener() {
        // Anything from a connection that was replaced in the meantime is ignored
        private fun ifCurrent(ws: WebSocket, action: () -> Unit) {
            scope.launch { if (ws === socket) action() }
        }

        override fun onOpen(webSocket: WebSocket, response: Response) {
            webSocket.send(JSONObject().put("token", link.token).put("after", link.seq).toString())
        }

        override fun onMessage(webSocket: WebSocket, text: String) {
            wake.acquire(15_000)
            ifCurrent(webSocket) {
                heard = SystemClock.elapsedRealtime()
                tries = 0
                onEvent(webSocket, JSONObject(text))
            }
        }

        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
            webSocket.close(1000, null)
            ifCurrent(webSocket) { onLost(code == 4403) }
        }

        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
            Log.i(TAG, "Connection lost: $t")
            ifCurrent(webSocket) { onLost(false) }
        }
    }

    private fun onLost(unlinked: Boolean) {
        socket = null
        if (unlinked) {
            link.forget()
            state.value = Connection.UNLINKED
            stopSelf()
            return
        }
        state.value = Connection.OFFLINE
        val wait = minOf(1L shl minOf(tries++, 6), 60L)
        retry = scope.launch {
            delay(wait * 1000)
            connect()
        }
    }

    private fun onEvent(ws: WebSocket, e: JSONObject) {
        when (e.getString("type")) {
            "hello" -> {
                state.value = Connection.ONLINE
                if (link.seq < 0) link.seq = e.optLong("seq")
            }
            "ping" -> ws.send("{}")
            "message" -> onMessage(Incoming.parse(e.getJSONObject("message")))
            "dismiss" -> notifier.dismiss(e.getLong("chat"))
        }
    }

    private fun onMessage(m: Incoming) {
        if (m.seq > 0) link.seq = m.seq
        // Several at once after a lost connection: only the newest needs to open the watch app
        newest?.let { if (delivery?.isActive == true && it.chat != m.chat) notifier.show(it) }
        newest = m
        delivery?.cancel()
        delivery = scope.launch {
            delay(150)
            deliver(m)
            newest = null
        }
    }

    private suspend fun deliver(m: Incoming) {
        val now = System.currentTimeMillis()
        val seen = watch.state()
        val how = Rules.decide(m, seen, now)
        Log.i(TAG, "Message: watch $seen, $how")
        when (how) {
            Delivery.OPEN -> if (!watch.open()) notifier.show(m)
            Delivery.NOTIFY -> notifier.show(m)
            Delivery.NOTHING -> {}
        }
    }

    companion object {
        private const val TAG = "signalpebble"
        private const val CHECK = "check"

        /** The bridge says something every four minutes. Silence for longer means the connection is dead. */
        const val CHECK_MS = 10 * 60_000L
        val state = MutableStateFlow(Connection.OFFLINE)
        private val http = Link.http.newBuilder().readTimeout(0, TimeUnit.SECONDS).build()

        fun start(context: Context, check: Boolean = false) {
            if (!Link(context).linked) return
            try {
                ContextCompat.startForegroundService(context, Intent(context, BridgeService::class.java).putExtra(CHECK, check))
            } catch (e: IllegalStateException) {
                // Without the battery exemption Android may refuse this in the background. Try again at the next check.
                Log.w(TAG, "Not allowed to start in the background: $e")
                WakeReceiver.schedule(context)
            }
        }

        fun stop(context: Context) = context.stopService(Intent(context, BridgeService::class.java))
    }
}
