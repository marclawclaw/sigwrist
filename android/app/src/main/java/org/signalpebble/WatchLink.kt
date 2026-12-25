package org.signalpebble

import android.content.Context
import io.rebble.pebblekit2.client.DefaultPebbleInfoRetriever
import io.rebble.pebblekit2.client.DefaultPebbleSender
import io.rebble.pebblekit2.common.model.TransmissionResult
import io.rebble.pebblekit2.model.Watchapp
import java.util.UUID
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

/** Talks to the Pebble app on this phone. */
class WatchLink(context: Context) : AutoCloseable {
    private val info = DefaultPebbleInfoRetriever(context)
    private val sender = DefaultPebbleSender(context)

    suspend fun state(): Watch = withContext(Dispatchers.IO) {
        try {
            withTimeoutOrNull(3000) {
                val apps = info.getConnectedWatches().first().map { info.getActiveApp(it.id).first() }
                when {
                    apps.isEmpty() -> Watch.NONE
                    apps.any { it?.id == APP } -> Watch.OUR_APP
                    apps.any { it?.type == Watchapp.Type.WATCHAPP } -> Watch.OTHER_APP
                    else -> Watch.FREE
                }
            } ?: Watch.FREE // no answer: opening the app tells us more
        } catch (_: RuntimeException) { // an older Pebble app without this information
            Watch.FREE
        }
    }

    /** True if at least one watch opened the app. */
    suspend fun open(): Boolean = withTimeoutOrNull(8000) {
        try {
            sender.startAppOnTheWatch(APP)?.values?.any { it == TransmissionResult.Success }
        } catch (_: RuntimeException) {
            null
        }
    } ?: false

    override fun close() = sender.close()

    companion object {
        val APP: UUID = UUID.fromString(BuildConfig.WATCHAPP_UUID)
    }
}
