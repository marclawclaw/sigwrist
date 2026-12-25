package org.signalpebble

import android.app.AlarmManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import androidx.core.app.RemoteInput
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject

/** Reply and reaction buttons, pressed on the phone or on the watch. */
class ReplyReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val chat = intent.getLongExtra(CHAT, -1)
        val emoji = intent.getStringExtra(EMOJI)
        val text = emoji ?: RemoteInput.getResultsFromIntent(intent)?.getCharSequence(KEY_TEXT)?.toString()
        if (chat < 0 || text.isNullOrBlank()) return
        val body = JSONObject().put("op", "android-" + UUID.randomUUID())
        if (emoji != null) body.put("react", emoji).put("msg", intent.getLongExtra(MSG, 0)) else body.put("text", text)
        val pending = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try {
                val notifier = Notifier(context)
                val sent = withTimeoutOrNull(9000) { Link(context).send(chat, body) } ?: Sent.UNKNOWN // receivers get ten seconds
                if (sent == Sent.YES) notifier.dismiss(chat) else notifier.failed(chat, text, unknown = sent == Sent.UNKNOWN)
            } finally {
                pending.finish()
            }
        }
    }

    companion object {
        const val KEY_TEXT = "text"
        const val CHAT = "chat"
        const val MSG = "msg"
        const val EMOJI = "emoji"
    }
}

/** Starts the connection after a restart of the phone, and looks after it while the phone sleeps. */
class WakeReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        BridgeService.start(context, check = true)
    }

    companion object {
        fun schedule(context: Context) {
            val intent = PendingIntent.getBroadcast(context, 1, Intent(context, WakeReceiver::class.java), PendingIntent.FLAG_IMMUTABLE)
            context.getSystemService(AlarmManager::class.java)
                .setAndAllowWhileIdle(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + BridgeService.CHECK_MS, intent)
        }
    }
}
