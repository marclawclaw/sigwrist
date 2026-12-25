package org.signalpebble

/** What the watch is doing right now. */
enum class Watch { NONE, FREE, OTHER_APP, OUR_APP }

enum class Delivery {
    /** Bring the watch app to the front. */
    OPEN,
    /** An ordinary notification, which the Pebble app passes on with its reply buttons. */
    NOTIFY,
    /** The watch app is open and shows the message itself. */
    NOTHING,
}

/** Decides how a message reaches the wearer without getting in the way. The bridge already leaves out what groups should not notify about. */
object Rules {
    fun decide(m: Incoming, watch: Watch, now: Long): Delivery = when {
        watch == Watch.OUR_APP -> Delivery.NOTHING
        watch == Watch.NONE || watch == Watch.OTHER_APP || !m.popup -> Delivery.NOTIFY
        // Nobody wants last night's messages to take over the watch when the connection comes back
        now - m.at > OLD_MS -> Delivery.NOTIFY
        else -> Delivery.OPEN
    }

    private const val OLD_MS = 10 * 60_000L
}
