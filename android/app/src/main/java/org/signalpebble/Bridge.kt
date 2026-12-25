package org.signalpebble

import android.content.Context
import android.content.SharedPreferences
import androidx.core.content.edit
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONObject

data class Incoming(
    val seq: Long, val chat: Long, val chatName: String, val dm: Boolean, val sender: String, val text: String,
    val msg: Long, val at: Long, val popup: Boolean, val quick: List<String>, val reactions: List<String>,
) {
    val title get() = if (dm || chatName == sender) sender else "$sender · $chatName"

    companion object {
        fun parse(o: JSONObject) = Incoming(
            o.optLong("seq"), o.getLong("chat"), o.getString("chat_name"), o.getBoolean("dm"), o.getString("sender"),
            o.getString("text"), o.optLong("msg"), o.getLong("at"), o.getBoolean("popup"),
            strings(o.optJSONArray("quick")), strings(o.optJSONArray("reactions")),
        )

        private fun strings(a: JSONArray?) = (0 until (a?.length() ?: 0)).map { a!!.getString(it) }
    }
}

/** UNKNOWN: it may still be on its way. */
enum class Sent { YES, NO, UNKNOWN }

/** The link to the bridge: where it is and how this phone proves itself. */
class Link(context: Context) {
    val prefs: SharedPreferences = context.getSharedPreferences("link", Context.MODE_PRIVATE)
    val server get() = prefs.getString("server", null)
    val token get() = prefs.getString("token", null)
    val user get() = prefs.getString("user", "")!!
    val linked get() = token != null
    var seq
        get() = prefs.getLong("seq", -1)
        set(v) = prefs.edit { putLong("seq", v) }

    /** Trades the one-time code from the web page for a token. False if the code is no longer valid. */
    suspend fun claim(server: String, code: String): Boolean {
        val (status, res) = post("$server/api/claim", null, JSONObject().put("code", code).put("name", android.os.Build.MODEL))
        if (status == 400) return false
        if (status != 200) throw IOException("HTTP $status")
        prefs.edit {
            clear()
            putString("server", server)
            putString("token", res.getString("token"))
            putString("user", res.getString("user"))
        }
        return true
    }

    fun forget() = prefs.edit { clear() }

    /** Sends a reply or reaction, with the same number each time so it arrives once at most. */
    suspend fun send(chat: Long, body: JSONObject): Sent {
        val url = "$server/api/chats/$chat/send"
        var last = Sent.NO
        for (wait in listOf(0L, 2000L, 5000L)) {
            delay(wait)
            try {
                val (status, _) = post(url, token, body)
                if (status == 200) return Sent.YES
                if (status in 400..404) return Sent.NO
                last = if (status == 504) Sent.UNKNOWN else Sent.NO
            } catch (_: IOException) {
                last = Sent.UNKNOWN // the bridge may have it, try again
            }
        }
        return last
    }

    private suspend fun post(url: String, token: String?, body: JSONObject) = withContext(Dispatchers.IO) {
        val request = Request.Builder().url(url).post(body.toString().toRequestBody("application/json".toMediaType()))
        if (token != null) request.header("Authorization", "Bearer $token")
        http.newCall(request.build()).execute().use { res ->
            val json = try { JSONObject(res.body.string()) } catch (_: org.json.JSONException) { JSONObject() }
            res.code to json
        }
    }

    companion object {
        val http: OkHttpClient = OkHttpClient.Builder().readTimeout(30, TimeUnit.SECONDS).build()
    }
}
