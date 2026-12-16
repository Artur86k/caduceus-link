package app.caduceus

import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import org.json.JSONObject

private fun ConnectivityManager.mobileRoute() = activeNetwork?.takeIf { network ->
    val caps = getNetworkCapabilities(network) ?: return@takeIf false
    caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) &&
        !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
        !caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
}

private fun relayError(error: Throwable): String {
    val detail = error.message.orEmpty()
    val hint = when {
        detail.contains("no such host", true) || detail.contains("lookup ", true) ->
            tr("Check the DNS name and its current IP address.")
        detail.contains("refused", true) ->
            tr("Connection refused. Check the relay port and whether Desktop is running.")
        detail.contains("timeout", true) || detail.contains("deadline", true) ->
            tr("Check port forwarding and Windows Firewall. Ask your provider about carrier-grade NAT.")
        else -> ""
    }
    return listOf(detail.ifBlank { tr("Connection failed") }, hint).filter { it.isNotBlank() }.joinToString("\n")
}

@Composable
internal fun RelayAddress(model: AppModel, online: Boolean) {
    val manager = LocalContext.current.getSystemService(ConnectivityManager::class.java)
    val scope = rememberCoroutineScope()
    var address by remember(model.pairing.relay) { mutableStateOf(model.pairing.relay) }
    var running by remember { mutableStateOf(false) }
    var result by remember { mutableStateOf("") }
    var failed by remember { mutableStateOf(false) }
    val enabled = !running && !model.pcBusy
    val changed = address.trim() != model.pairing.relay
    fun runCheck(fetch: Boolean, save: Boolean = false) {
        running = true
        result = ""
        failed = false
        scope.launch {
            try {
                if (fetch) {
                    address = Link.post("/caduceus/relay-address", JSONObject()).getString("address")
                } else {
                    val mobile = manager?.mobileRoute()
                    val verified = model.checkRelay(address.trim(), save)
                    val route = if (mobile != null && mobile == manager?.mobileRoute())
                        tr("PC reached over mobile data.") else tr("PC reached on the current network.")
                    result = listOf(route, verified, if (save) tr("Address saved.") else "").joinToString(" ").trim()
                }
            } catch (e: Exception) {
                failed = true
                result = relayError(e)
            } finally {
                running = false
            }
        }
    }

    OutlinedTextField(
        value = address, onValueChange = { address = it; result = "" },
        modifier = Modifier.fillMaxWidth(), singleLine = true, enabled = enabled,
        label = { Text(tr("Relay address")) }, placeholder = { Text("home.example.org:47900") },
    )
    Text(tr("For an outside test, turn off Wi-Fi and VPN and use mobile data."),
        style = MaterialTheme.typography.bodySmall, modifier = Modifier.padding(vertical = 6.dp))
    OutlinedButton(enabled = enabled && online, onClick = { runCheck(true) }, modifier = Modifier.fillMaxWidth()) {
        Text(tr("Get from PC"))
    }
    OutlinedButton(enabled = enabled && address.isNotBlank(), onClick = { runCheck(false) }, modifier = Modifier.fillMaxWidth()) {
        Text(tr("Test connection"))
    }
    if (changed) {
        Button(enabled = enabled && address.isNotBlank(), onClick = { runCheck(false, true) }, modifier = Modifier.fillMaxWidth()) {
            Text(tr("Verify and save"))
        }
    }
    if (running) LinearProgressIndicator(Modifier.fillMaxWidth())
    if (result.isNotEmpty()) Text(result, style = MaterialTheme.typography.bodyMedium,
        color = if (failed) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.primary)
}
