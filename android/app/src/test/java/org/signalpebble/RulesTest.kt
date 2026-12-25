package org.signalpebble

import org.junit.Assert.assertEquals
import org.junit.Test

class RulesTest {
    private val now = 1_000_000_000L
    private fun message(dm: Boolean = true, popup: Boolean = true, at: Long = now) =
        Incoming(1, 1, "Chat", dm, "Ben", "Hi", 1, at, popup, listOf("OK"), listOf("👍"))

    @Test fun opensOnAFreeWatch() = assertEquals(Delivery.OPEN, Rules.decide(message(), Watch.FREE, now))

    @Test fun doesNotInterruptOtherApps() = assertEquals(Delivery.NOTIFY, Rules.decide(message(), Watch.OTHER_APP, now))

    @Test fun staysOnThePhoneWithoutAWatch() = assertEquals(Delivery.NOTIFY, Rules.decide(message(), Watch.NONE, now))

    @Test fun leavesItToTheOpenApp() = assertEquals(Delivery.NOTHING, Rules.decide(message(), Watch.OUR_APP, now))

    @Test fun respectsTheSwitch() = assertEquals(Delivery.NOTIFY, Rules.decide(message(popup = false), Watch.FREE, now))

    @Test fun oldMessagesDoNotOpen() = assertEquals(Delivery.NOTIFY, Rules.decide(message(at = now - 3_600_000), Watch.FREE, now))

    @Test fun groupsOpenWheneverTheBridgeSaysSo() = assertEquals(Delivery.OPEN, Rules.decide(message(dm = false), Watch.FREE, now))
}
