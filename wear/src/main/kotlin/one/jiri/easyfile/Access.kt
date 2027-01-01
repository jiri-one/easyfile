package one.jiri.easyfile

import android.content.Context
import android.content.Intent
import android.os.SystemClock.elapsedRealtime
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.SendChannel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

enum class Wifi { STARTING, MISSING, OTHER, READY }

data class AccessState(
    val until: Long? = null,
    val wifi: Wifi = Wifi.STARTING,
    val address: String? = null,
    val paired: Boolean = true,
    val error: String? = null,
)

data class Transfer(val name: String, val done: Long, val total: Long)

data class Pairing(val code: String? = null, val machine: String? = null)

object Access {
    private val scope = CoroutineScope(Dispatchers.Main.immediate)
    private val pairingLock = Mutex()
    private val mutable = MutableStateFlow(AccessState())
    val state: StateFlow<AccessState> = mutable.asStateFlow()

    fun prepare(context: Context) {
        val app = context.applicationContext
        scope.launch {
            runCatching { ready(app) }.onFailure { if (state.value.until == null) ended(it) }
        }
    }

    internal suspend fun ready(app: Context) {
        withContext(backend.io) {
            backend.ensure(app)
            devices()
        }
    }

    fun open(context: Context) {
        val previous = state.value.until
        val end = maxOf(previous ?: 0L, elapsedRealtime()) + 600_000L
        mutable.update { it.copy(until = end, error = null) }
        if (previous == null) {
            runCatching { checkNotNull(context.startForegroundService(Intent(context, AccessService::class.java))) }
                .onFailure { ended(it) }
        }
    }

    fun close() {
        mutable.update { if (it.until == null) it else it.copy(until = elapsedRealtime()) }
    }

    internal fun ended(error: Throwable? = null) {
        mutable.update { AccessState(paired = it.paired, error = error?.message ?: error?.toString()) }
    }

    internal fun wifi(status: Wifi, address: String? = null) {
        mutable.update { it.copy(wifi = status, address = address) }
    }

    fun transfer(): Flow<Transfer?> = flow {
        var last: Transfer? = null
        while (true) {
            last = if (state.value.until != null && backend.moving) backend.current() ?: last else null
            emit(last)
            delay(1000)
        }
    }.flowOn(backend.io)

    private fun devices(): List<JSONObject> {
        val devices = JSONArray(backend.call("GET", "/v1/devices"))
        mutable.update { it.copy(paired = devices.length() > 0) }
        return List(devices.length(), devices::getJSONObject)
    }

    fun pairing(): Flow<Pairing> = channelFlow {
        state.map { it.until != null && it.address != null }.distinctUntilChanged().collectLatest { available ->
            if (!available) return@collectLatest send(Pairing())
            try {
                pairingLock.withLock { pair() }
            } catch (_: IOException) {
                send(Pairing())
            }
        }
    }.flowOn(backend.io)

    private suspend fun SendChannel<Pairing>.pair() {
        val before = devices().associate { it.getString("id") to it.getLong("paired") }
        var expires = 0L
        var device: JSONObject? = null
        try {
            while (device == null) {
                if (System.currentTimeMillis() >= expires) {
                    val reply = JSONObject(backend.call("POST", "/v1/pairing"))
                    expires = reply.getLong("expires") / 1_000_000
                    send(Pairing(code = reply.getString("code")))
                }
                delay(1000)
                device = devices().firstOrNull { before[it.getString("id")] != it.getLong("paired") }
            }
            send(Pairing(machine = device.getString("name")))
        } finally {
            if (device == null) backend.call("DELETE", "/v1/pairing")
        }
    }
}
