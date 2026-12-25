package org.signalpebble

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.RemoteInput
import androidx.core.content.ContextCompat

/** Notifications for messages that cannot open on the watch. The Pebble app copies them there. */
class Notifier(private val context: Context) {
    private val manager = NotificationManagerCompat.from(context)

    init {
        val system = context.getSystemService(NotificationManager::class.java)
        system.createNotificationChannel(NotificationChannel(MESSAGES, context.getString(R.string.channel_messages), NotificationManager.IMPORTANCE_HIGH))
        system.createNotificationChannel(NotificationChannel(SERVICE, context.getString(R.string.channel_service), NotificationManager.IMPORTANCE_MIN))
    }

    private fun home() = PendingIntent.getActivity(context, 0, Intent(context, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)

    fun service(): Notification = NotificationCompat.Builder(context, SERVICE)
        .setSmallIcon(R.drawable.ic_message).setContentTitle(context.getString(R.string.service_text))
        .setOngoing(true).setContentIntent(home()).build()

    fun message(m: Incoming): Notification {
        val builder = NotificationCompat.Builder(context, MESSAGES)
            .setSmallIcon(R.drawable.ic_message).setContentTitle(m.title).setContentText(m.text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(m.text))
            .setCategory(NotificationCompat.CATEGORY_MESSAGE).setVisibility(NotificationCompat.VISIBILITY_PRIVATE)
            .setWhen(m.at).setShowWhen(true).setAutoCancel(true).setContentIntent(home())
        val input = RemoteInput.Builder(ReplyReceiver.KEY_TEXT).setLabel(context.getString(R.string.reply))
            .setChoices(m.quick.toTypedArray()).build()
        // The Pebble app leaves out buttons that say they open something on the phone, which is the default
        builder.addAction(
            NotificationCompat.Action.Builder(0, context.getString(R.string.reply), intent(m, null, 0))
                .addRemoteInput(input).setAllowGeneratedReplies(true).setShowsUserInterface(false)
                .setSemanticAction(NotificationCompat.Action.SEMANTIC_ACTION_REPLY).build(),
        )
        m.reactions.take(2).forEachIndexed { i, emoji ->
            builder.addAction(NotificationCompat.Action.Builder(0, emoji, intent(m, emoji, i + 1)).setShowsUserInterface(false).build())
        }
        return builder.build()
    }

    private fun intent(m: Incoming, emoji: String?, slot: Int): PendingIntent {
        val intent = Intent(context, ReplyReceiver::class.java).setAction("${m.chat}/${m.msg}/$slot")
            .putExtra(ReplyReceiver.CHAT, m.chat).putExtra(ReplyReceiver.MSG, m.msg).putExtra(ReplyReceiver.EMOJI, emoji)
        // Android fills in the typed text, so the intent for replies has to be mutable
        val mutable = if (emoji == null && Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else if (emoji == null) 0 else PendingIntent.FLAG_IMMUTABLE
        return PendingIntent.getBroadcast(context, 0, intent, PendingIntent.FLAG_UPDATE_CURRENT or mutable)
    }

    fun show(m: Incoming) = post(m.chat, message(m))

    fun failed(chat: Long, text: String, unknown: Boolean) = post(
        chat,
        NotificationCompat.Builder(context, MESSAGES).setSmallIcon(R.drawable.ic_message)
            .setContentTitle(context.getString(if (unknown) R.string.maybe_sent else R.string.not_sent, text)).setAutoCancel(true).setContentIntent(home()).build(),
    )

    private fun post(chat: Long, notification: Notification) {
        if (Build.VERSION.SDK_INT < 33 || ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) {
            manager.notify("chat", chat.toInt(), notification)
        }
    }

    fun dismiss(chat: Long) = manager.cancel("chat", chat.toInt())

    companion object {
        const val MESSAGES = "messages"
        const val SERVICE = "service"
    }
}
