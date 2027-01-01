package one.jiri.easyfile

import android.content.Context
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.flowOf

enum class Wifi { STARTING, MISSING, OTHER, READY }

data class AccessState(
    /** By SystemClock.elapsedRealtime(), null while closed. A running transfer keeps the access open longer. */
    val until: Long? = null,
    val wifi: Wifi = Wifi.STARTING,
    val address: String? = null,
    val paired: Boolean = true,
    val error: String? = null,
)

data class Transfer(val name: String, val done: Long, val total: Long)

data class Pairing(val code: String? = null, val machine: String? = null)

object Access {
    private val mutable = MutableStateFlow(AccessState())
    val state: StateFlow<AccessState> = mutable.asStateFlow()

    fun open(context: Context) {}

    fun close() {}

    fun transfer(): Flow<Transfer?> = flowOf(null)

    fun pairing(): Flow<Pairing> = flowOf(Pairing())
}
