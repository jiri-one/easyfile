package one.jiri.easyfile

import android.content.Context
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

enum class Obstacle { PERMISSION, SIGNATURE, OLDER, PHONE, UNREADABLE }

data class Offer(
    val path: String,
    val app: String,
    val version: String = "",
    val installed: String? = null,
    val obstacle: Obstacle? = null,
    val installing: Boolean = false,
    val failure: String? = null,
)

object Offers {
    private val mutable = MutableStateFlow(emptyList<Offer>())
    val list: StateFlow<List<Offer>> = mutable.asStateFlow()

    fun refresh(context: Context) {}

    fun install(context: Context, path: String) {}

    fun forget(context: Context, path: String) {}
}
