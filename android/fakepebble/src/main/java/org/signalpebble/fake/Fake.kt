package org.signalpebble.fake

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.util.Log
import io.rebble.pebblekit2.PebbleKitProviderContract.ActiveApp
import io.rebble.pebblekit2.PebbleKitProviderContract.ConnectedWatch
import io.rebble.pebblekit2.common.model.PebbleDictionary
import io.rebble.pebblekit2.common.model.TransmissionResult
import io.rebble.pebblekit2.common.model.WatchIdentifier
import io.rebble.pebblekit2.server.BasePebbleKitProvider
import io.rebble.pebblekit2.server.BasePebbleSenderReceiver
import java.util.UUID
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.map

const val OURS = "acb94093-68c2-4255-b87e-0c3da71dfeae"
val watch = MutableStateFlow("face")

class Sender : BasePebbleSenderReceiver() {
    private fun answer(result: TransmissionResult) = if (watch.value == "none") emptyMap() else mapOf(WatchIdentifier("w1") to result)

    override suspend fun sendDataToPebble(callingPackage: String?, watchappUUID: UUID, data: PebbleDictionary, watches: List<WatchIdentifier>?) =
        answer(TransmissionResult.FailedNoPermissions)

    override suspend fun startAppOnTheWatch(watchappUUID: UUID, watches: List<WatchIdentifier>?): Map<WatchIdentifier, TransmissionResult> {
        Log.i("fakepebble", "opened $watchappUUID")
        if (watchappUUID.toString() == OURS && watch.value != "none") watch.value = "ours"
        return answer(TransmissionResult.Success)
    }

    override suspend fun stopAppOnTheWatch(watchappUUID: UUID, watches: List<WatchIdentifier>?) = answer(TransmissionResult.Success)
}

class Info : BasePebbleKitProvider() {
    override fun onCreate(): Boolean {
        initialize()
        return true
    }

    override fun getConnectedWatches() = watch.map {
        if (it == "none") emptyList() else listOf(mapOf<String, Any?>(
            ConnectedWatch.ID to "w1", ConnectedWatch.NAME to "Pebble", ConnectedWatch.PLATFORM to "emery", ConnectedWatch.REVISION to "x",
            ConnectedWatch.FIRMWARE_VERSION_MAJOR to 4, ConnectedWatch.FIRMWARE_VERSION_MINOR to 9, ConnectedWatch.FIRMWARE_VERSION_PATCH to 0, ConnectedWatch.FIRMWARE_VERSION_TAG to "",
        ))
    }

    override fun getActiveApp(watch: WatchIdentifier) = org.signalpebble.fake.watch.map {
        mapOf<String, Any?>(
            ActiveApp.ID to if (it == "ours") OURS else "11111111-1111-1111-1111-111111111111", ActiveApp.NAME to it,
            ActiveApp.TYPE to if (it == "face") ActiveApp.TYPE_VALUE_WATCHFACE else ActiveApp.TYPE_VALUE_WATCHAPP,
        )
    }
}

class Control : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        watch.value = intent.getStringExtra("watch") ?: "face"
        Log.i("fakepebble", "watch: ${watch.value}")
    }
}
