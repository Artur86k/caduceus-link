# Caduceus Link Desktop on a home PC: a worked example

This page installs and configures Caduceus Link Desktop the way it runs on the author's home PC. The [README](../README.md) and the [whole-chain guide](SETUP.md) explain every choice; this page makes the choices for you and gives the exact values. Follow it from top to bottom and you get the same setup.

This guide covers version 0.1.19 on Windows 10 or 11. The last table lists Linux paths. The optional OmniVoice loader is for Windows.

## The setup at a glance

| What | Value on the home PC |
|---|---|
| Program folder | `%LocalAppData%\Programs\Caduceus Link`, with the folder `relay` next to `caduceus-desktop.exe` |
| Settings folder | `%AppData%\caduceus` |
| Name of the PC | `home-pc` |
| Relay | The owner's own small Linux server, TCP port 47900, installed by Desktop over SSH |
| Hermes Agent | On the same PC. Desktop finds the `hermes` command by itself |
| Hermes's default model | A cloud model |
| Local model | A model server on the same PC, listed in Hermes under `custom_providers` |
| Profile `clean` | Exists, and its model is the local one |
| Speech to text | On the PC: `stt.provider: local`, model `small`, on the processor |
| Voice | Made on the PC by Piper: `en_US-hfc_female-medium` for English, `ru_RU-denis-medium` for Russian |
| `ffmpeg` | On the `PATH`, so the voice travels as MP3 |
| Start with Windows | On |
| Pairing code lifetime | 10 minutes |
| Let phones connect | On |
| Phones | Each paired once with a QR code |

The program takes no video memory and about 20 MB of RAM while its window is closed, so it does not get in the model's way.

## The whole path, hop by hop

```mermaid
flowchart LR
    subgraph PH["Phone, anywhere"]
        APP["Caduceus Link app"]
    end
    subgraph SRV["Your server, public address"]
        REL["Caduceus Link Relay<br/>listens on TCP 47900"]
    end
    subgraph PC["The PC, behind the home router"]
        DESK["Caduceus Link Desktop"]
        HER["Hermes Agent<br/>gateway on 127.0.0.1"]
        PIPER["Piper<br/>voice, a local process"]
        LOCAL["Model server on the PC<br/>127.0.0.1:PORT/v1"]
    end
    subgraph LAN["Another computer at home, optional"]
        NEAR["Model server<br/>192.168.x.x:PORT/v1"]
    end
    CLOUD["Cloud model<br/>only when you allow it"]

    APP -- "1: dials out, TCP 47900" --> REL
    DESK -- "2: dials out, TCP 47900" --> REL
    APP <-. "3: end-to-end encrypted session,<br/>the relay sees sealed bytes only" .-> DESK
    DESK -- "4: Hermes chats:<br/>one ticket per request" --> HER
    HER -- "5: the chat's model" --> LOCAL
    HER -- "5: or" --> NEAR
    HER -. "5: or" .-> CLOUD
    DESK -- "6: Model only chats, wake-up,<br/>model state: past Hermes" --> LOCAL
    DESK -- "6: or" --> NEAR
    DESK -- "7: reading aloud" --> PIPER
```

| Hop | Who starts it | Where to | What travels |
|---|---|---|---|
| 1 | The phone | The relay, TCP 47900 | Sealed bytes. The phone proves who it is to the relay |
| 2 | Desktop | The relay, TCP 47900 | Sealed bytes. No port is opened on the PC or on the home router |
| 3 | The phone | Desktop, through the relay | Everything the app and the PC say to each other, encrypted from end to end |
| 4 | Desktop | Hermes, on the same PC only | Chats, files, speech. Desktop asks Hermes for a ticket for each request |
| 5 | Hermes | The model server of the chat | The conversation. On the PC, on another computer at home, or in the cloud if you allowed that in the app |
| 6 | Desktop | A model server on the PC or at home | "Model only" chats, the early wake-up of the model, its state, suggested messages. Never a cloud model |
| 7 | Desktop | Piper, a process on the PC | The text to read aloud; the sound goes back to the phone through hop 3 |

What is spoken on hops 4 to 6, request by request, is in [CONNECTIONS.md](CONNECTIONS.md).

The **Setup check** page of Desktop, and **Settings**, **Setup check** in the app, test hops 2, 4, 5 and 6 and the voice, and say what to do about each one that fails.

## Before you start

1. **Hermes works on this PC.** This prints `391`:

   ```sh
   hermes -z "What is 17 times 23? Answer with the number only."
   ```

   If it does not, set Hermes up first: [SETUP.md, Step 2](SETUP.md#step-2-hermes-agent).
2. **Choose where to run the relay.** The server setup shown above uses a Linux server with a public address, SSH access and TCP port 47900 free. You can also use an existing invite or host the relay directly in Desktop with a reachable PC address.
3. **Python 3.10 or newer** is installed, for the voice. The home PC has Python 3.13.

## 1. Install

1. Download `caduceus-link-desktop-VERSION-windows-x64.zip` from the [Releases](../../../releases) page.
2. Compare the checksum with the line in `SHA256SUMS.txt`:

   ```powershell
   Get-FileHash caduceus-link-desktop-VERSION-windows-x64.zip
   ```

3. Unpack the zip into `%LocalAppData%\Programs\Caduceus Link`. Keep the folder `relay` next to the exe.
4. Start `caduceus-desktop.exe`. If Windows says **Windows protected your PC**, choose **More info**, then **Run anyway**: the programs are not code-signed.

There is no installer and no administrator right is needed.

## 2. Connect the PC to the relay

The window asks how to connect. Type `home-pc`, or your own name, into **Name of this PC, as your phone will show it**.

**Run the relay in Desktop**

Choose **Run the relay on this PC (no server)** on first setup. Enter the DNS name or IP address that the phone will use, the TCP port and the PC name. Click **Start relay and connect**. Desktop creates the invite internally and connects over loopback. Pausing the link or quitting Desktop stops the listener.

For internet access you must forward one TCP port on the router and allow Desktop through the firewall. For a private LAN or VPN use the PC's address on that network and skip the forward. Read [the setup and phone checks](RELAY.md#b-the-relay-on-the-pc-with-a-fixed-public-address) before pairing. Switching an existing installation to another relay requires pairing again.

**Install a new relay on a server**

1. Choose **Install the relay on my server for me**.
2. Give the server's address, the SSH port (22), the SSH user name and a password or a key file. Leave the relay port at 47900.
3. Click **Check the server**. Compare the fingerprint with your server's, then click **This is my server**.
4. Read **What will happen on the server** and click **Install**.

The password is used once and is not stored. Desktop opens the port in the server's `ufw` firewall. A firewall in your hosting company's panel you open yourself: TCP 47900.

**A relay runs already**

Choose **I have an invite code** and paste the code. Or go the SSH way as above and, after the check, choose **Use the relay that is already there**: nothing changes on the server.

**Check.** The **Overview** page shows two green dots: **Relay** with "Connected to" and your server's address, and **Hermes** with "Running on this PC".

## 3. Preferences

Open **Preferences** and set:

| Setting | Value |
|---|---|
| **Name of this PC, as phones show it when pairing** | `home-pc` |
| **Start with Windows** | On |
| **Pairing code lifetime** | 10 |
| **Make the voice on this PC** | On, after step 4 |

On the **Overview** page leave **Let phones connect** on.

With **Start with Windows** on, the program starts when you log in, without a window, and sits next to the clock. Click its icon to open the window. The model server and Hermes's background part do not need to run first: Desktop starts Hermes's part when a phone asks, and wakes the model when the app opens.

## 4. The voice made on the PC

### OmniVoice on Windows

OmniVoice is optional. The Windows ZIP includes `omni_cuda.py`, a loader for a local NVIDIA GPU. You supply the Python environment, [OmniVoice model](https://huggingface.co/k2-fsa/OmniVoice) and reference recordings. The loader uses CUDA and bfloat16. The first model load can take about a minute.

Choose a folder for the runtime, for example `C:\OmniVoice`. Put `omni_cuda.py` there and the complete model files directly under `omni-model`. Create a Python environment named `.venv-omni-gpu` in the same folder. Install a CUDA build of PyTorch compatible with your GPU, then install `omnivoice==0.2.1`, `soundfile` and `numpy` in that environment. Add at least one profile under `omni-voices` as described below.

Quit any running Desktop instance. From the extracted Windows ZIP folder, run these PowerShell commands. The environment variable applies to this session and programs started from it.

```powershell
$env:CADUCEUS_OMNIVOICE = 'C:\OmniVoice'
.\caduceus-desktop.exe
```

1. Open **Preferences** and turn on **Make the voice on this PC**.
2. Choose a speaker beside each language. The list comes from the profiles installed on this PC. Desktop saves the choice automatically.
3. Use **Listen** to hear the selected voice on the computer. The same profile is used for phone replies in that language. The phone needs no new pairing.

Each language has its own reference recordings. The names identify presets within that language. A mixed-language reply may switch profiles. Piper choices are saved separately.

On Android, open **Settings → Voice → Voice of the PC** and tap a language. **Listen** plays a preview on this phone without changing the selection. Tap a speaker to save it for this phone and PC, or choose **PC default** to follow the desktop. Turn off **Speak with the phone's own voice** to hear the selected speakers during conversations. The PC must be connected and running the version that advertises speaker profiles. Older versions only list the languages.

To add a profile, put a mono 24 kHz WAV file and its exact UTF-8 transcript in `C:\OmniVoice\omni-voices` or the corresponding folder under your chosen root. Use a clear 3–10 second clip you have permission to use. For example, name the files `en_US-River-OmniVoice.wav` and `en_US-River-OmniVoice.txt`. Use a name of up to 32 letters (A–Z, a–z), digits or underscores. The available locale prefixes are `en_US`, `de_DE`, `es_ES`, `fr_FR`, `ru_RU`, `uk_UA` and `zh_CN`. Open Preferences to select the new entry.

### Local speech recognition on Windows

The Windows ZIP includes `Setup-Voice-Recognition.bat` and `voice_setup.py`. These add multilingual Whisper Base to an **existing OmniVoice installation**. Complete [OmniVoice on Windows](#omnivoice-on-windows) first, including the NVIDIA runtime, model and at least one speaker profile. The batch file uses the Python environment in that folder. It leaves the global Python installation and Hermes settings alone.

1. Extract the entire ZIP. Quit Desktop from its tray menu and double-click **Setup-Voice-Recognition.bat**. Run it as the Windows user who runs Desktop.
2. The tool looks for `CADUCEUS_OMNIVOICE`, a runtime beside the batch file, then `C:\OmniVoice`. If prompted, enter the trusted folder containing `.venv-omni-gpu`, `omni_cuda.py`, `omni-model` and `omni-voices`.
3. Type **Y** when prompted to install missing Python packages and download [Whisper Base](https://huggingface.co/Systran/faster-whisper-base). Downloads need internet access. The tool checks the cached model on the CPU using generated silence. It does not record your microphone or test the GPU.
4. After the test passes, choose **Y** to start Desktop. Turn on **Preferences → Make the voice on this PC** and wait for the worker to load.
5. In Android **Settings → Voice**, turn off **Speak with the phone's own voice**. Choose **Fast local recognition** for CPU transcription or **Real-time conversation** for adaptive pauses and GPU recognition when available. Start a conversation, grant microphone access and ask a short question. Check that the transcript appears in the chat.

For later launches, open PowerShell in the extracted ZIP folder. Replace the sample path with your runtime folder. The first command checks recognition offline without starting Desktop. The second runs the same check and starts Desktop with that folder.

```powershell
.\Setup-Voice-Recognition.bat --check "C:\OmniVoice"
.\Setup-Voice-Recognition.bat --start "C:\OmniVoice"
```

The launcher sets the runtime folder for that process only. If Windows starts Desktop automatically without OmniVoice, quit it first and use `--start`. If the voice switches are missing, check that both apps are updated, the local voice is enabled and **Listen** works. Rerun the batch file with `--setup` to install missing files. If Python reports that pip is missing, run `& 'C:\OmniVoice\.venv-omni-gpu\Scripts\python.exe' -m ensurepip` in PowerShell, adjusting the path as needed.

### Answering a Hermes question

When **Hermes asks** appears, tap a numbered option or type a custom answer. For a question with checkboxes, select all the options you want and tap **Confirm**. Tap a checked option again to remove it.

In a hands-free conversation, the phone reads the question and its options. Wait for the readout to finish or tap to skip it. Say “option two” or the option’s name. Say “repeat” to hear the question again. For multiple choices, say “one and three”, then “confirm”. If Hermes asks an open question, speak your answer normally. Requests to approve actions still require manual input.

#### Voice Lock and faster conversations

Update both Desktop and Android to 0.1.19 or later to use these settings.

**Voice Lock** is optional. In Android **Settings → Voice**, choose a speaker for each language and turn on **Voice Lock**. The app saves the switch for this paired PC. With PC voices active, it uses the opening language to choose one speaker for the entire reply. The next reply can use a different language. **Read aloud** uses the full text to choose a single speaker. A missing speaker stops playback and leaves the text on screen. Android and online voices will not take over.

If OmniVoice generates silence, Desktop retries the same speaker at full quality. If the retry fails, you can tap **Read aloud** to try the completed reply again. The lock keeps the same reference recording. Pitch and phrasing can still vary. For bilingual reading with a different voice for each language, leave the switch off.

1. In Android **Settings → Voice**, choose **Use PC voices** if the phone is currently doing the reading. Leave **Allow a voice from the internet** off for local speech. Choose a speaker for each language or keep the PC default.
2. Under **Voice generation**, choose **Fast** for a quicker start, **Balanced** for the default, or **Quality** for the original generation settings. These use 8, 12 and 16 OmniVoice steps respectively. Try Quality if Fast mispronounces names or sounds uneven.
3. Optionally enable **Fast local recognition** before starting a hands-free conversation. This uses multilingual Whisper Base on the PC CPU. The smaller model can miss words. Turn it off to return to the recognition service configured in Hermes. The switch only affects hands-free speech. It does not change the chat model or where the transcript goes.
4. In **Settings → Hands-free conversation**, choose **Short** for an 800 ms pause between turns. Use **Normal** if replies interrupt your pauses. If the microphone misses your voice, turn off **Interrupt by speaking** and tap to interrupt instead.

Fast recognition requires an active OmniVoice worker with `faster-whisper` installed in its Python environment and `Systran/faster-whisper-base` already in its local Hugging Face cache. The worker loads the model on first use without downloading anything. If it becomes unavailable, the conversation stops with a message. The app does not switch recognition services on its own.

With fast recognition enabled, the phone sends completed microphone phrases as 16 kHz mono IMA ADPCM over the encrypted link. Desktop returns 24 kHz mono MP3 at 48 kbps when an encoder is available. Voice generation and recognition settings are saved separately for each paired PC.

#### Real-time conversation

1. Start Desktop with OmniVoice and wait for the voice worker to finish loading. On Android, open **Settings → Voice**, use PC voices, pick your speakers, and turn on **Real-time conversation** for this PC.
2. In **Settings → Hands-free conversation**, choose **Short** for adaptive pauses. The app can finish a clear turn after 460 ms of silence and waits up to 800 ms in noisier rooms or after hesitation. Normal and Long retain their usual timing.
3. For an entirely local conversation, long-press **New chat**, select **Temporary chat, model only** and start a conversation. Real-time mode leaves the chat model unchanged, so an ordinary cloud chat still sends the transcript to that model.

During hands-free use, real-time mode temporarily selects Fast synthesis, locks the narrator for each reply, and requests brief spoken answers unless you ask for detail. Local Whisper uses the GPU when supported and switches to the CPU when memory is tight. The phone can send up to three partial recordings per long phrase for live captions on fast links. Only the completed transcript is submitted to the chat. The PC can return a short Model only answer together with its MP3. Longer answers stream in phrases.

End the conversation to restore your usual speech settings. Turn off **Real-time conversation** to disable these overrides for future conversations. On phones where **Interrupt by speaking** makes the microphone too quiet, use tap to interrupt.

#### Realtime1-Mini for Model only voice chats

On Windows, set `CADUCEUS_REALTIME1` to an absolute directory on a fast SSD and restart Desktop. Keep the existing OmniVoice setup enabled. This build was tested with an RTX 3080 Ti, llama.cpp b13541 for CUDA 12.4, and these files under that directory.

- `llama/llama-server.exe` and the matching DLLs
- `models/Realtime1-Mini-Thinker-Q4_K_M.gguf`
- `models/mmproj-Realtime1-Mini-Thinker-Q8_0.gguf`

In Android **Settings → Voice**, use PC voices and enable **Realtime1-Mini**. Long-press **New chat**, choose **Model only** or **Temporary chat, model only**, then tap **Start a conversation**. Changes apply when starting a conversation. Typed messages and Hermes chats keep their usual model.

The phone detects a pause and sends the completed turn over the paired link. Realtime1-Mini hears the recording and generates text. OmniVoice speaks the reply. Keep each turn under one minute. With **Fast local recognition** off, the usual path skips Whisper and shows `[Voice message]` in the chat. Earlier spoken questions without captions are omitted from text history. Turn recognition on for Whisper captions and spoken commands. If direct generation fails, the app tries local recognition and the regular Model only route. Turn off **Realtime1-Mini** to use the previous voice path.

Desktop waits for idle Qwen4 in Strata on port 47831 before unloading its weights. Busy or queued work prevents the switch. Starting a cold model may take tens of seconds. Desktop releases its loopback voice server at the end of the conversation, after 90 seconds of inactivity, or for a regular model request. The next text request can wake Qwen4.

### Piper

In PowerShell:

```powershell
$v = "$env:APPDATA\caduceus\voice"
py -m venv "$v\venv"
& "$v\venv\Scripts\python.exe" -m pip install piper-tts
mkdir "$v\voices"
& "$v\venv\Scripts\python.exe" -m piper.download_voices en_US-hfc_female-medium --download-dir "$v\voices"
& "$v\venv\Scripts\python.exe" -m piper.download_voices ru_RU-denis-medium --download-dir "$v\voices"
```

Then in **Preferences**:

1. Switch on **Make the voice on this PC**.
2. Pick `hfc_female` for English and `denis` for Russian. **Listen** plays a sample of each.

Take other voices for other languages from [rhasspy/piper-voices](https://huggingface.co/rhasspy/piper-voices). Text in a language without a voice here is read by the phone's own voice.

Install `ffmpeg` and put it on the `PATH`, for example with `winget install Gyan.FFmpeg`. Without it the sound travels as WAV, which is much larger. The home PC runs piper-tts 1.8.

## 5. What Hermes needs for this setup

Desktop needs no setting inside Hermes for itself. These settings of Hermes decide what the app can do, and the home PC has all of them.

**A local model server in the list.** In Hermes's `config.yaml`, with your own port and model name:

```yaml
custom_providers:
  - name: My server
    base_url: http://127.0.0.1:PORT/v1
    model: MODEL-NAME
    api_key: no-key-required
    api_mode: chat_completions
```

With this entry the app offers the local model, marks it **local**, loads it when the app opens, and can open "Model only" chats.

**A cloud model as the default** is optional. Choose it with `hermes model`; Hermes asks for the key itself. The app does not use it until you agree to **Use a cloud model?** on the phone, or switch on **Allow cloud models** there.

**The profile `clean`**, for the kinds "Clean Hermes chat" and "Temporary chat":

```sh
hermes profile create clean
hermes -p clean model
```

Choose the local model for it, so temporary chats never leave the PC.

**Speech to text on the PC:**

```yaml
stt:
  enabled: true
  provider: local
  local:
    model: small
    device: cpu
    compute_type: int8
```

## 6. Pair the phones

1. Install the app on the phone from the `.apk` file of the release.
2. In Desktop open **Phones** and click **Show pairing code**.
3. In the app tap **Scan the code**.

Do this once for each phone. Under **Paired phones** give each one a name you recognise with **Rename**. A phone you no longer use you take off with **Remove**.

On the phone, tap the model's name under the title of a new chat and pick the model for new chats: the local one, or **As set in Hermes**.

## 7. Check

First open **Setup check** in the Desktop window. Every line should be green, or yellow for an optional part you did not set up. A red line says what is missing and gives the commands. The app has the same check under **Settings**, **Setup check**.

| Try | You should see |
|---|---|
| The **Overview** page | Two green dots, and your phone under **Phones** |
| The app, on mobile data | **Connected to home-pc** |
| Ask "What is 17 times 23?" | 391 |
| Hold **New chat**, choose **Temporary chat**, ask anything | An answer from the local model |
| Tap **Read aloud** under an answer | The answer in the PC's voice, within a few seconds |
| Restart the PC and log in | The icon next to the clock, and the app connects again without a click on the PC |

## What the settings folder holds afterwards

`%AppData%\caduceus` on the home PC:

| File or folder | Holds |
|---|---|
| `agent.json` | The PC's name and key, the relay's address and key, the paired phones, the voice choice |
| `desktop.json` | The pairing code lifetime, and the server's address and SSH user name for the next relay update. No password |
| `desktop.log` | The activity log |
| `voice\venv`, `voice\voices` | Piper and its voices |
| `webview` | The window's own browser data |

The part of `agent.json` that this page sets, without the keys:

```json
{
  "name": "home-pc",
  "services": { "hermes": "@hermes" },
  "voice": {
    "on": true,
    "voices": { "en": "en_US-hfc_female-medium", "ru": "ru_RU-denis-medium" }
  }
}
```

The window writes this file; you do not edit it by hand, except to add `"hermes_command"` when Hermes is in an unusual place.

**Never copy this folder to another PC.** It holds the PC's key, and two PCs with one key push each other off the relay. For a second PC, repeat this page there with another name and choose **Use the relay that is already there**; then add it in the app under **Settings**, **PCs**, **Add a PC**.

## Other places

| What | Windows | Linux |
|---|---|---|
| Program | `%LocalAppData%\Programs\Caduceus Link` | Installed by the `.deb` package, or any folder for the `.tar.gz` |
| Desktop's settings | `%AppData%\caduceus` | `~/.config/caduceus` |
| Hermes's settings | `%LocalAppData%\hermes\config.yaml` | `~/.hermes/config.yaml` |
| The `clean` profile | `%LocalAppData%\hermes\profiles\clean\config.yaml` | `~/.hermes/profiles/clean/config.yaml` |
| Start with the PC | **Start with Windows** | **Start when I log in** |

To keep the settings somewhere else, start the program with `--dir FOLDER`. **Start with Windows** then remembers that folder. `--background` starts it without the window.

## Update

1. Right-click the icon next to the clock and choose **Quit**.
2. Unpack the new zip over the old files.
3. Start `caduceus-desktop.exe`.

Settings, pairings and voices stay. **Log and about**, **Check for updates** tells you when a newer release is out.
