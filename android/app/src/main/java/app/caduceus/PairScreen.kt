package app.caduceus

import android.Manifest
import androidx.activity.compose.BackHandler
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import kotlinx.coroutines.launch

/** First screen of a phone that is not paired yet. With [onCancel] it adds one more PC to a phone that is. */
@Composable
fun PairScreen(model: AppModel, scanned: String, onScannedUsed: () -> Unit, onScan: () -> Unit, onCancel: (() -> Unit)? = null) {
    if (onCancel != null) BackHandler(onBack = onCancel)
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var typed by rememberSaveable { mutableStateOf("") }
    // A code waiting for the owner to confirm: the code itself, the PC name and the relay address.
    var candidate by remember { mutableStateOf<Triple<String, String, String>?>(null) }
    var candidateKnown by remember { mutableStateOf(false) } // this phone is paired with that PC already
    var codeError by remember { mutableStateOf<String?>(null) }

    fun consider(code: String) {
        codeError = null
        model.pairError = null
        scope.launch {
            try {
                val (pc, relay, agent) = Link.describeCode(code.trim())
                candidateKnown = agent.isNotEmpty() && model.pcs.any { it.agent == agent }
                candidate = Triple(code.trim(), pc, relay)
            } catch (e: Exception) {
                codeError = tr("This is not a Caduceus Link pairing code.")
            }
        }
    }

    LaunchedEffect(scanned) {
        if (scanned.isNotEmpty()) {
            consider(scanned)
            onScannedUsed()
        }
    }

    val cameraPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) onScan() else codeError = tr("Without the camera, paste the code as text instead.")
    }

    Surface(Modifier.fillMaxSize()) {
        Column(
            Modifier.systemBarsPadding().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Spacer(Modifier.height(24.dp))
            Text(if (onCancel != null) tr("Add a PC") else "Caduceus Link", style = MaterialTheme.typography.headlineLarge, fontWeight = FontWeight.SemiBold)
            Text(
                if (onCancel != null) tr("Pair this phone with one more PC. The PCs it is paired with stay, and you choose which one to use in the settings or in the list of chats.")
                else tr("Talk to Hermes on your own PC from anywhere. Messages are encrypted between this phone and the PC. The relay in between only passes them on and cannot read them."),
                style = MaterialTheme.typography.bodyLarge,
            )
            Spacer(Modifier.height(4.dp))
            Text(tr("To connect this phone"), style = MaterialTheme.typography.titleMedium)
            Text(tr("1. On the PC, open Caduceus Link Desktop and start pairing a phone."), style = MaterialTheme.typography.bodyMedium)
            Text(tr("2. Scan the code it shows. It works once and expires after ten minutes."), style = MaterialTheme.typography.bodyMedium)

            Button(
                onClick = {
                    if (ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
                        onScan()
                    } else {
                        cameraPermission.launch(Manifest.permission.CAMERA)
                    }
                },
                enabled = !model.pairBusy,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Icon(painterResource(R.drawable.ic_camera), null, Modifier.size(20.dp))
                Text("  " + tr("Scan the code"))
            }

            Text(tr("Or paste the code as text:"), style = MaterialTheme.typography.bodyMedium)
            OutlinedTextField(
                value = typed,
                onValueChange = { typed = it },
                placeholder = { Text("cad-pair:...") },
                // A code is not a sentence: no capital first letter, no corrections.
                keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(
                    capitalization = androidx.compose.ui.text.input.KeyboardCapitalization.None,
                    autoCorrectEnabled = false,
                    keyboardType = androidx.compose.ui.text.input.KeyboardType.Ascii,
                ),
                maxLines = 4,
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedButton(
                onClick = { consider(typed) },
                enabled = typed.isNotBlank() && !model.pairBusy,
                modifier = Modifier.fillMaxWidth(),
            ) { Text(tr("Use this code")) }

            if (model.pairBusy) {
                CircularProgressIndicator(Modifier.align(Alignment.CenterHorizontally))
                Text(tr("Pairing. The PC agent must be running."), style = MaterialTheme.typography.bodyMedium)
            }
            (codeError ?: model.pairError)?.let {
                Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium)
            }
            if (onCancel != null) {
                TextButton(onClick = onCancel, enabled = !model.pairBusy, modifier = Modifier.fillMaxWidth()) { Text(tr("Cancel")) }
            }
        }
    }

    candidate?.let { (code, pc, relay) ->
        AlertDialog(
            onDismissRequest = { candidate = null },
            title = { Text(tr("Pair with this PC?")) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(tr("PC: %s", pc))
                    Text(tr("Relay: %s", relay))
                    if (candidateKnown) Text(tr("This phone is paired with this PC already. Pairing again replaces that pairing."))
                    Text(
                        tr("Only continue if this is the code from your own PC. After pairing, this phone can use Hermes there."),
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    candidate = null
                    model.pair(code)
                }) { Text(tr("Pair")) }
            },
            dismissButton = { TextButton(onClick = { candidate = null }) { Text(tr("Cancel")) } },
        )
    }
}
