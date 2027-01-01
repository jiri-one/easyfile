package one.jiri.easyfile

import android.os.SystemClock.elapsedRealtime

fun secondsUntil(until: Long) = ((until - elapsedRealtime() + 999) / 1000).coerceAtLeast(0).toInt()

fun clock(seconds: Int) = "%d:%02d".format(seconds / 60, seconds % 60)
