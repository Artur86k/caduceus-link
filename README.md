# Caduceus Link

Chat with [Hermes Agent](https://github.com/NousResearch/hermes-agent) on your Windows or Linux PC from an Android phone. Send files, search a conversation, or talk hands-free with a local voice.

**[Download Caduceus Link 0.1.21](https://github.com/Artur86k/caduceus-link/releases/latest)** · [Setup guide](docs/SETUP.md) · [Choose a relay](docs/RELAY.md)

The phone and PC encrypt their connection end to end. You control the relay that carries the traffic. It can run inside Desktop, so you can use a home connection or a private VPN without renting a server. Hermes can still send data to any external model, tool or speech service you configure.

| Part | Runs on | What it is |
|---|---|---|
| **Caduceus Link** | Android phone, Android 8 or newer | Chat, pictures, files, voice conversation, notifications |
| **Caduceus Link Desktop** | the PC that runs Hermes | A small program in the system tray. It admits paired phones and passes their requests to Hermes |
| **Caduceus Link Relay** | Inside Desktop or on a separate server | Connects the phone and PC and forwards encrypted traffic |

**New in 0.1.21** · Browse earlier chats by Hermes agent, search across agents and remember a separate model choice for each agent on each PC. Model only voice chats can use [Realtime1-Mini on Windows](docs/DESKTOP.md#realtime1-mini-for-model-only-voice-chats).

---

## Contents

- [How it fits together](#how-it-fits-together)
- [What the app can do](#what-the-app-can-do)
- [Why it is private](#why-it-is-private)
- [Kinds of chat](#kinds-of-chat)
- [Voice](#voice)
- [What you need](#what-you-need)
- [Install from a release](#install-from-a-release)
- [Set up](#set-up)
- [The whole set, from the model to the phone](docs/SETUP.md)
- [Caduceus Link Desktop on a home PC: a worked example, with every hop of the connection](docs/DESKTOP.md)
- [The connections on the PC: Hermes and the model server, with Strata, llama.cpp, Ollama and LM Studio](docs/CONNECTIONS.md)
- [Where the relay can run: a server, the PC itself, or a private network](docs/RELAY.md)
- [Planned work](TODO.md)
- [Update and remove](#update-and-remove)
- [Build](#build)
- [What is in this repository](#what-is-in-this-repository)
- [Known limits](#known-limits)
- [Licence](#licence)

Setting up everything from nothing, the language model and Hermes included, is in [docs/SETUP.md](docs/SETUP.md). A deeper description of every layer is in [ARCHITECTURE.md](ARCHITECTURE.md). A clickable map of every interface is in [docs/connection-map.html](docs/connection-map.html).

---

## How it fits together

```mermaid
flowchart LR
    subgraph Phone["Your phone"]
        U["Caduceus Link app<br/>screens (Kotlin)"]
        C["Link core<br/>(Go, native library)"]
        U <--> C
    end
    subgraph VPS["Your server"]
        R["Caduceus Link Relay<br/>one TCP port<br/>sees only sealed bytes"]
    end
    subgraph PC["Your PC"]
        A["Caduceus Link Desktop<br/>(the PC agent)"]
        H["Hermes Agent<br/>chats, tools, memory"]
        S["Model server<br/>local or cloud"]
        A -- "this PC only,<br/>one ticket per request" --> H
        H --> S
    end
    C -- "dials out" --> R
    A -- "dials out" --> R
    C -. "end-to-end encrypted session" .-> A
```

The diagram shows a separate relay server. Both devices connect out to it. When Desktop hosts the relay, the PC connects over loopback and the phone uses the address you provide. For public access, forward one TCP port to the PC. A private LAN or VPN needs no public port forward. See [the network options and their limits](docs/RELAY.md).

Hermes can use a local model on the PC or a cloud provider you choose.

The same picture as one column, from the model down to the screen:

<p align="center"><img src="docs/structure.svg" width="420" alt="On the PC the language model is loaded by an inference server, Hermes calls it, and Caduceus Link Desktop forwards requests to Hermes. Caduceus Link Desktop and the phone both dial out to a relay on your server. An end-to-end encrypted session runs from the phone to Caduceus Link Desktop, through the relay."></p>

### One request, step by step

```mermaid
sequenceDiagram
    participant Ph as Phone
    participant Re as Relay
    participant Ag as Caduceus Link Desktop
    participant He as Hermes

    Ag->>Re: connects at start and stays connected
    Ph->>Re: "I want PC X"
    Re->>Ag: "phone Y is asking"
    Ag->>Re: opens a second connection for this phone
    Note over Ph,Ag: from here the relay only copies bytes
    Ph->>Ag: end-to-end handshake, phone proves its key
    Ag->>Ph: accepted
    Ph->>Ag: request for Hermes
    Ag->>He: the same request plus a fresh single-use ticket
    He-->>Ph: answer, streamed back through the same path
```

---

## What the app can do

- **Find chats by agent.** In Earlier chats, tap an agent to filter the list or choose **All** to search across agents. Tap the plus next to a group to start a chat with that agent.
- **Chat with Hermes** as at the PC: streamed answers, the model's reasoning, tool activity, approvals and questions from Hermes.
- **Search the current chat.** Tap **⋮** on a message to copy, share or find text. Choose a matching snippet to jump to that message.
- **Send pictures and files.** Pictures are shrunk on the phone. Text files, PDFs and anything else go to Hermes as attachments, up to 100 MB each.
- **Receive pictures and audio** that Hermes produced, and save them on the phone.
- **Talk hands-free.** The phone hears when you start and stop speaking, the PC turns speech into text, and the answer is read aloud while it is still being written. You can interrupt by voice.
- **Talk in the car.** With the phone connected to a car or a headset over Bluetooth, a conversation uses the hands-free connection, as a phone call does: the car's own microphone and its echo removal. A conversation that is already running moves over when the car connects, and back when it goes. A setting switches this off.
- **Choose the model per chat.** A tap on the chat's title lists the models Hermes offers, marked local or cloud.
- **Choose the kind of chat**: with Hermes's memory, without it, straight to the model, or temporary. See [Kinds of chat](#kinds-of-chat).
- **Use several PCs.** One phone can be paired with more than one PC, each with its own Hermes. You pick the PC in the settings or above the list of chats. Each PC has its own key, chats and models.
- **Set the thinking level** per chat, rename, put away and erase chats, take a message back.
- **Share into the app.** Text, links, pictures and files that another app shares land in the message field of a new chat.
- **Familiar gestures.** A swipe to the right on a chat pulls out the list of earlier chats, and a swipe to the left puts it away. With several PCs paired, a swipe along the top bar goes over to the next or the previous PC.
- **See what Hermes did.** A tap on a step of an answer, such as "Running a command", opens it: the command or the query it was given and what came back, each with a button that copies it.
- **Ask about selected text.** Select text in a browser or another app and choose "Ask Caduceus Link" in the menu that appears: the text lands in the message field of a new chat.
- **Ask again.** The newest message can be changed and asked anew, and the answer to it can be written again. Messages with pictures or files are left out of this.
- **Copy** an answer or a piece of code with one tap.
- **Find, pin and keep chats.** The list of chats has a search field, a chat can be pinned to the top, and any chat can be saved or shared as a Markdown file. Chats with Hermes are found by their name and first message, chats with the model alone by everything in them.
- **Start from an idea.** An empty chat offers a few beginnings of messages. They are part of the app, and the model is not asked for them.
- **See how the model is doing.** A tap on the chat's title also shows whether the model on the PC is in memory, whether it is answering somebody, and how full the graphics card is.
- **Start a conversation from outside the app**, with a tile in the phone's quick settings or by pressing and holding the app's icon.
- **Set the sizes.** The text of the app and the buttons and message field of the chat each have their own size setting. The settings are divided into parts and have a search field.
- **Get suggestions for the next message.** After an answer, the model on the PC can propose up to three short messages you might send next; a tap puts one into the message field. Off until you turn it on, and only for chats whose model runs on the PC.
- **Setup check.** A page in the settings, and one in the PC program, looks at every part between the phone and the model and says what works, what is missing and how to put it right, with the commands to type.
- **Check for updates** with a button in the settings. The app asks GitHub for the newest version only when you tap it, and your browser downloads the new file. The app also says when Caduceus Link Desktop on the PC is older than itself.
- **Get a notification** when a long task is done or Hermes needs an answer. No push service is involved.
- **Seven languages** for the app's own words: English, German, Spanish, French, Russian, Ukrainian, Chinese.

Caduceus Link Desktop on the PC:

- Shows the state of the link and of Hermes, and starts Hermes's background part when it is not running.
- Pairs a phone with a QR code, lists paired phones, renames and removes them.
- Runs the relay on this PC or installs and updates a separate Linux relay over SSH.
- Reads replies aloud with optional [Piper](https://github.com/OHF-Voice/piper1-gpl) or [OmniVoice on Windows](docs/DESKTOP.md#omnivoice-on-windows). Voice models and recordings are installed separately.
- Loads the local model as soon as you open the app on the phone, so the first answer does not wait for it.
- Checks for a newer version when you press the button under **Log and about**. It asks GitHub only then, and opens the download page in your browser.

---

## Why it is private

```mermaid
flowchart LR
    P["Phone"] -- "leg 1: Noise XK" --> R["Relay"]
    AG["Caduceus Link Desktop"] -- "leg 1: Noise XK" --> R
    P == "leg 2: Noise IK, end to end,<br/>carried through the relay as opaque bytes" ==> AG
```

| Leg | Between | What it protects |
|---|---|---|
| Relay leg, `Noise_XK_25519_ChaChaPoly_BLAKE2s` | phone or PC, and the relay | Each side proves who it is to the relay and checks that it reached the right relay |
| End to end, `Noise_IK_25519_ChaChaPoly_BLAKE2s` | phone and PC | Everything said. The relay holds none of these keys |

Who can see what:

| | Relay operator | Network observer | Someone with the phone | Someone with the PC |
|---|---|---|---|---|
| Which PC and phone talk, when, how much | yes | sizes and times only | n/a | n/a |
| Messages, pictures, files, voice | **no** | **no** | yes | yes |
| Hermes tickets and passwords | no | no | no | yes |

- **Identity is a key pair.** Every phone, PC and relay makes one X25519 key pair at first start and keeps it on that device.
- **Pairing is the boundary.** The PC shows a QR code that is valid for ten minutes and holds a one-time secret. The phone scans it and from then on is admitted by its key alone. A paired phone can do in Hermes what you can do at the PC. A lost phone is removed in Caduceus Link Desktop.
- **Hermes is never exposed.** Its gateway stays on a loopback port of the PC. No Hermes credential leaves the PC.

### Nothing goes to a cloud service unless you allow it

Two switches in the app are off until you turn them on:

| Switch | While it is off |
|---|---|
| **Allow cloud models** | The model list shows local models only. If Hermes itself is set to a cloud model, the app asks before the first message and sends nothing until you agree |
| **Allow a voice from the internet** | Answers are read by a voice made on the PC, or by the phone's own offline voice. No text is sent to a speech service |

By default, the phone uses the speech recognition service configured in Hermes. For hands-free conversations, **Fast local recognition** and **Real-time conversation** use Whisper Base on the paired PC. Your chat model and its access to the transcript stay the same.

One limit lies in Hermes and not in the app: the model that reads pictures for Hermes's own tools is set once per Hermes profile, not per chat. A chat on a local model still sends a picture to a cloud service if that Hermes setting names one.

---

## Kinds of chat

```mermaid
flowchart TB
    APP["Caduceus Link app"] --> K{"Kind of chat"}
    K -- "Hermes chat" --> HM["Hermes, main profile<br/>tools, memory, skills"]
    K -- "Clean Hermes chat" --> HC["Hermes, profile 'clean'<br/>tools, no notes about you"]
    K -- "Temporary chat" --> HT["Hermes, profile 'clean', hidden<br/>erased from the PC when you leave"]
    K -- "Model only" --> MO["Model server on the PC or at home<br/>Hermes never sees it"]
    HM --> MS["Model the chat runs on<br/>local or cloud"]
    HC --> MS
    HT --> MS
    MO --> LM["Local model"]
```

| Kind | Runs through | Kept where | Good for |
|---|---|---|---|
| Hermes chat | Hermes, with its tools, memory and skills | Hermes on the PC | Everyday work |
| Clean Hermes chat | Hermes's second profile, named `clean` | Hermes on the PC | Tasks that should not use, or add to, Hermes's notes about you |
| Model only | The model server on the PC or in the network at home, past Hermes | The phone only | A quick question to the bare model |
| Temporary chat | Hermes's `clean` profile, hidden from every list | Nowhere: erased when you leave it | Something you do not want kept |
| Temporary chat, model only | The model server on the PC or in the network at home | Nowhere | The same, without tools |

The clean and temporary kinds need a second Hermes profile named `clean`. You create it once in Hermes.

---

## Voice

<p align="center"><img src="docs/voice-turn.svg" width="420" alt="The phone's listener sends each finished phrase to Whisper on the PC. Hermes and the model write the answer. The phone cuts the answer into pieces and asks for each piece as speech, which comes back as MP3 and is played. A piece that is refused is spoken by the phone's own voice instead."></p>

**You speak.** The phone cuts what the microphone hears into phrases. Each finished phrase goes to the PC and is recognised while you are still talking. When you stop for about a second, the phrases are joined into one message.

**When Hermes asks a question**, tap a numbered choice or say its name or number. If you see checkboxes, select several choices and tap **Confirm**, or say “one and three” followed by “confirm”. Say “repeat” to hear the question again.

**Voice Lock.** With OmniVoice on the PC, turn on **Settings → Voice → Voice Lock** on Android to keep one narrator for an entire reply. The app uses your speaker for the opening language, including when a sentence contains foreign words. If speech generation fails, reading stops and the text stays visible. See [voice settings and recovery](docs/DESKTOP.md#voice-lock-and-faster-conversations).

**Automatic playback with Voice Lock off.** The app divides the answer into sentences as it arrives. The diagram shows how it chooses a voice for each piece.

```mermaid
flowchart LR
    T["A piece of the answer"] --> L{"Voice made on the PC<br/>has this language?"}
    L -- yes --> PCV["Piper or OmniVoice on the PC"]
    L -- no --> I{"Voice from the internet<br/>allowed by you?"}
    I -- yes --> HV["Hermes's speech service"]
    I -- no --> PV["Phone's own offline voice"]
    HV -- "refused twice" --> PV
    PCV --> Q["Ordered queue"] --> SPK["Loudspeaker"]
    HV --> Q
    PV --> Q
```

**You interrupt.** While Hermes speaks the microphone stays open on phones that remove their own echo. A sound holds the speech at once. Words stop it. One or two words only stop it, a longer sentence is sent as your next message, and silence lets the speech go on. On phones where the echo removal does not work, you interrupt by tapping.

---

## What you need

| | |
|---|---|
| **PC** | Windows 10 or 11, or Linux with a desktop (tried on Ubuntu 24.04), with [Hermes Agent](https://github.com/NousResearch/hermes-agent) installed and working: it answers you in its own window before you add the phone. Tested with Hermes 0.23. The program's window needs Microsoft Edge WebView2 on Windows, which Windows 11 has and Windows 10 gets with Edge, and a Chromium-type browser on Linux |
| **Server** | Any small Linux server with a public address and one free TCP port (default 47900). The relay is a single file and uses a few megabytes of memory. No server? With a public address at home, or a private network of your own, the PC can carry the relay itself: [docs/RELAY.md](docs/RELAY.md) |
| **Phone** | Android 8 or newer |
| **Optional** | Python with [Piper](#5-optional-the-voice-made-on-the-pc) or [OmniVoice](docs/DESKTOP.md#omnivoice-on-windows) and `ffmpeg` for compressed speech |
| **To build** | Go 1.24 or newer. For the app also: JDK 17, the Android SDK (platform 36) and the Android NDK |

Caduceus Link Desktop runs on Windows and on Linux desktops. The agent without a window, `caduceus agent run`, is plain Go and also builds on macOS, where it has not been run.

---

## Install from a release

The [Releases](../../releases) page has these files. `VERSION` stands for the number of the release.

| File | For |
|---|---|
| `caduceus-link-desktop-VERSION-windows-x64.zip` | The PC. Caduceus Link Desktop, and in the folder `relay` the relay for Linux servers, which Desktop can install for you |
| `caduceus-link-desktop_VERSION_amd64.deb`, `..._arm64.deb` | A Linux PC with Debian, Ubuntu or a relative. The same program, the command line and the relay for servers |
| `caduceus-link-desktop-VERSION-linux-amd64.tar.gz`, `...-arm64.tar.gz` | A Linux PC of any other kind: the same files, unpacked by hand |
| `caduceus-link-VERSION-android-arm64.apk` | The phone |
| `caduceus-link-relay-VERSION-linux-amd64`, `...-linux-arm64` | The server, only when you install the relay by hand and without the zip |
| `caduceus-link-cli-VERSION-windows-x64.exe` | Windows command line for the agent, relay and test client. Choose the Windows ZIP for the desktop app. |
| `SHA256SUMS.txt` | Checksums of all of them |

**On the PC**

1. Unpack the zip into a folder that stays, for example `%LocalAppData%\Programs\Caduceus Link`. Keep the folder `relay` next to `caduceus-desktop.exe`.
2. Start `caduceus-desktop.exe`. The programs are not code-signed yet, so Windows may say **Windows protected your PC**: choose **More info**, then **Run anyway**. To be sure the file is the one from this page, compare its checksum first: `Get-FileHash caduceus-link-desktop-VERSION-windows-x64.zip` in PowerShell, against the line in `SHA256SUMS.txt`.
3. Go on with [Set up](#set-up).

Nothing is installed into Windows: there is no installer and no administrator right is needed. The settings, this PC's key and the list of paired phones are kept in `%AppData%\caduceus`. The program listens on this PC only, so the Windows firewall does not ask.

- The window is the program's own. Its page is drawn by Microsoft Edge WebView2, which is part of Windows 11 and comes to Windows 10 with Edge. It uses no video memory, and closing the window ends everything that drew it; the program itself stays next to the clock.
- On a PC without WebView2, or when it fails, the page opens as a window of Edge, Chrome, Chromium or Brave instead. To ask for that yourself, set the environment variable `CADUCEUS_WINDOW=browser`.

**On a Linux PC**

```sh
sudo apt install ./caduceus-link-desktop_VERSION_amd64.deb
```

Then start **Caduceus Link Desktop** from the menu of your desktop. Without the package, unpack the `.tar.gz` anywhere and start `./caduceus-desktop`; it adds itself to the menu, for your user only.

- The window is drawn by a Chromium-type browser: Chrome, Chromium, Edge or Brave. With only Firefox the page opens as an ordinary tab.
- The icon in the top bar needs a desktop that shows such icons. Ubuntu does; plain GNOME needs the extension "AppIndicator and KStatusNotifierItem Support". Without the icon the program still runs: start it again to get the window back, and stop it with **Quit** in the window.
- Messages and the dialog for choosing a file use `zenity`, the icon uses `python3-gi`. Ubuntu has both; the package recommends them.
- Settings are kept in `~/.config/caduceus`.

**On the phone**

Open the `.apk` file on the phone and allow the installation when Android asks. Play Protect may ask once more, because the app does not come from the Play Store.

From version 0.1.7 the app is signed with the author's own key. The versions up to 0.1.6 were signed with a development key, and Android does not install one over the other: on a phone that holds 0.1.6 or older, remove the app first, install the new one and pair the phone again. The chats with Hermes stay on the PC. The "model only" chats, which are kept on the phone alone, go with the old app.

---

## Build

```sh
git clone https://github.com/Artur86k/caduceus-link.git
cd caduceus-link

# everything works?
go test ./...

# the command line: relay, agent without a window, test clients
go build -o bin/caduceus.exe ./cmd/caduceus

# the relay, for a Linux server
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/caduceus-linux-amd64 ./cmd/caduceus

# Caduceus Link Desktop for Windows
go build -ldflags "-H=windowsgui" -o bin/caduceus-desktop.exe ./cmd/caduceus-desktop
```

The app, from a Unix-style shell (on Windows: Git Bash):

```sh
# 1. the native library, built from the Go code with the Android NDK
bash android/build-native.sh                # or: bash android/build-native.sh arm64-v8a

# 2. the app
cd android
./gradlew :app:assembleDebug
# result: android/app/build/outputs/apk/debug/app-debug.apk
```

`android/build-native.sh` finds the NDK through `ANDROID_NDK_HOME`, or the newest one under the Android SDK. Gradle finds the SDK through `android/local.properties` (`sdk.dir=...`) or `ANDROID_HOME`.

Everything a release hands out is built in one go with `bash tools/release.sh`: the zip for a Windows PC with the relay inside, the packages for a Linux PC, the relay files, the command line and the app, with their checksums, in `dist/`.

A small build to hand out, signed with your own key:

```sh
./gradlew :app:assembleRelease -Pslim=arm64-v8a
```

It is signed when `android/local.properties` has a line `signing.properties=/path/to/keystore.properties`, and that file names `storeFile`, `storePassword`, `keyAlias` and `keyPassword`. Without the line the build stays unsigned. Keep the key and that file out of the repository.

---

## Set up

This section sets up the three parts of Caduceus Link on a PC where Hermes already works. For the whole chain, with the language model, Hermes and a check after every step, follow [docs/SETUP.md](docs/SETUP.md). For one finished setup with every value filled in, the author's home PC, see [docs/DESKTOP.md](docs/DESKTOP.md).

```mermaid
sequenceDiagram
    actor You
    participant Srv as Your server
    participant PC as Caduceus Link Desktop
    participant Ph as Phone

    You->>PC: start Caduceus Link Desktop
    You->>PC: give the server's address and SSH login
    PC->>Srv: copies the relay, starts it, asks for an invite
    Srv-->>PC: invite: address, relay key, enrolment token
    Note over PC,Srv: the PC is now registered with the relay
    You->>PC: "Pair a phone"
    PC-->>You: QR code, valid ten minutes
    You->>Ph: scan the code in the app
    Ph->>PC: first handshake with the one-time secret
    Note over Ph,PC: paired: from now on the phone's key is enough
```

The relay does not have to be on a rented server. [docs/RELAY.md](docs/RELAY.md) lists the variants: a server, the PC itself with one forwarded port, another device at home, or a private network with nothing open.

### 1. Choose where to run the relay

**On this PC** · Choose **Run the relay on this PC (no server)**. Enter the address your phone can reach and the TCP port. Desktop handles the invite and local connection. For home internet access, configure the router and firewall yourself. Ordinary IPv4 forwarding will fail behind carrier-grade NAT. See [the connection checks](docs/RELAY.md#b-the-relay-on-the-pc-with-a-fixed-public-address).

**On a Linux server**

Start `caduceus-desktop.exe` on the PC. The window asks how to connect this PC to a relay. Choose **Install the relay on my server for me**, and give the server's address and an SSH login: root, or a user that may use `sudo` without a password. A password or a key file both work. Caduceus Link Desktop shows what it found and what it will do, then copies the relay over SSH, installs it as a service and registers this PC. The password is used once and never stored.

- The relay program comes from the folder `relay` next to `caduceus-desktop.exe`, for x86-64 and for ARM64 servers. When you build from source, put `caduceus-linux-amd64` into that folder, or next to the exe.
- The port is opened in the server's own firewall when that is `ufw`. Any other firewall, and the one in your hosting company's panel, you open yourself: TCP 47900.

### 1. The relay, by hand

Copy the relay program and `caduceus-relay.service` to the server. Both are in the folder `relay` of the zip; in the source tree the service file is `deploy/caduceus-relay.service`. Then, on the server:

```sh
sudo install -m 755 caduceus-linux-amd64 /usr/local/bin/caduceus     # caduceus-linux-arm64 on an ARM server
sudo cp caduceus-relay.service /etc/systemd/system/
sudo systemctl enable --now caduceus-relay
# open TCP port 47900 in the firewall, then:
sudo caduceus relay invite --public YOUR.SERVER.ADDRESS:47900 --state /var/lib/caduceus
```

The last command prints an invite code that begins `cad-relay:`. Paste it into Caduceus Link Desktop under **I have an invite code**. The same code registers every PC you add to this relay, and the command prints it again whenever you need it, so treat it like a password.

### 2. The PC

Caduceus Link Desktop now shows **Connected** and the state of Hermes. It starts Hermes's background part when needed. In **Preferences** you can let it start with Windows.

It looks for the `hermes` command on the `PATH`, in `%LocalAppData%\hermes\bin`, in `.hermes\bin` and in `.local\bin` of your user folder. While Hermes is not found it keeps looking, so you can install Hermes after Caduceus Link Desktop. If Hermes is somewhere else, write its full path as `"hermes_command"` into `%AppData%\caduceus\agent.json` and start the program again.

Without a window the same is done with:

```sh
caduceus agent init INVITE-CODE
caduceus agent run
caduceus agent pair          # shows the QR code in the terminal
```

### 3. The phone

Install the app, open it and scan the QR code that Caduceus Link Desktop shows under **Pair a phone**. The app says **Connected to** and the name of your PC. That is all.

To use the clean and temporary kinds of chat, create a second Hermes profile named `clean`: `hermes profile create clean`, then choose its model with `hermes -p clean model`.

Your speech is turned into text by Hermes's own speech-to-text. To keep it on the PC, set that to a local model in Hermes's `config.yaml`: `stt.provider: local`.

### 4. Another PC

One phone can use several PCs, each with its own Hermes, and one relay serves them all.

1. On the other PC, unpack and start Caduceus Link Desktop as above.
2. Connect it to the relay you already have. Either choose **Install the relay on my server for me**, give the same SSH login, and after the check choose **Use the relay that is already there**: nothing is changed on the server. Or choose **I have an invite code** and paste the code of your relay.
3. Choose **Pair a phone** there.
4. In the app: **Settings**, **PCs**, **Add a PC**, and scan the code. The PCs you had stay paired. You change PC in the settings or above the list of chats.

Each PC has its own key and its own list of phones. Do not copy `%AppData%\caduceus` from one PC to another: two PCs with one key would push each other off the relay.

### 5. Optional: the voice made on the PC

Without this the phone reads answers with its own voice. With it, the PC makes the voice with [Piper](https://github.com/OHF-Voice/piper1-gpl), a free program that runs on the processor and needs no internet. It goes into the folder `voice` inside the settings folder. In PowerShell:

```powershell
$v = "$env:APPDATA\caduceus\voice"
py -m venv "$v\venv"
& "$v\venv\Scripts\python.exe" -m pip install piper-tts
mkdir "$v\voices"
& "$v\venv\Scripts\python.exe" -m piper.download_voices en_US-lessac-medium --download-dir "$v\voices"
```

Add a voice for every language you speak with Hermes; the names are listed at [rhasspy/piper-voices](https://huggingface.co/rhasspy/piper-voices). A language without a voice here is read by the phone. Then switch on **Make the voice on this PC** in Caduceus Link Desktop. With `ffmpeg` on the `PATH` the sound travels as MP3, which is much smaller; without it as WAV. If `py` is not found, write `python` in its place. Tested with Python 3.13 and piper-tts 1.8.

### Trying it without a phone

The command line has a test client that plays the phone on a computer:

```sh
caduceus client pair CODE                    # the pairing code as text
caduceus client chat "What is 17 times 23?"
caduceus client forward                      # Hermes's gateway on 127.0.0.1:9120, through the link
```

---

## Update and remove

**Update.** Stop the running program first: click its icon next to the clock with the right mouse button and choose **Quit**. Put the new files over the old ones and start it again. Settings and pairings stay. Starting a newer program while the older one runs only tells you to close the older one. A newer relay is put on the server from Caduceus Link Desktop, under **Relay**: after the check it says which version runs on the server, and that there is nothing to update when it is already the one this PC brings. Or copy the file by hand and restart the service.

**Remove from the PC.** Switch off **Start with Windows** in the preferences, choose **Quit**, and delete the program's folder and `%AppData%\caduceus`. On each phone, unpair from that PC in the app's settings.

**Remove the relay from the server.**

```sh
sudo systemctl disable --now caduceus-relay
sudo rm /usr/local/bin/caduceus /etc/systemd/system/caduceus-relay.service
sudo rm -rf /var/lib/private/caduceus /var/lib/caduceus
```

---

## What is in this repository

```
cmd/
  caduceus/            command line: relay, agent, and test clients
  caduceus-desktop/    Caduceus Link Desktop for the PC
  libcaduceus/         the phone's native library (JNI entry points)
  aectest/             development tool for the echo canceller
internal/
  keys/  wire/         key pairs, both Noise legs, framing, pairing and invite codes
  relay/               the relay server
  agent/               the PC agent: relay link, pairing, phones, Hermes tickets, local voice
  client/  core/       everything the phone does that is not a screen
  bridge/              the single doorway between the app's screens and the core
  desktop/             Caduceus Link Desktop: control page, tray icon, autostart, relay installer
  aec/                 optional echo canceller (SpeexDSP), off by default
  e2etest/             tests that run relay, agent and client against a stand-in Hermes
android/               the app (Kotlin, Jetpack Compose) and the script that builds the native library
third_party/speexdsp/  the echo canceller's source, unchanged
deploy/                a systemd unit for the relay
docs/                  diagrams and the connection map
tools/                 helpers for testing against a real Hermes; release.sh builds what a release hands out
```

One language, Go, covers the relay, the PC agent, Caduceus Link Desktop and the whole non-visual half of the phone app. The code that runs in the phone also runs in the command line test client, so most behaviour can be tested on a computer.

```mermaid
flowchart TB
    subgraph Kotlin["App, Kotlin and Jetpack Compose"]
        SC["Screens"] --> AM["AppModel<br/>state and rules"]
        AM --> VA["Voice<br/>microphone, player"]
        AM --> LK["Link"]
    end
    subgraph Go["libcaduceus.so, Go"]
        BR["bridge<br/>JSON in, JSON out"] --> CO["core<br/>link, Hermes calls, files"]
        CO --- LI["listener<br/>hands-free hearing"]
        CO --- SP["speech<br/>speaking in pieces"]
    end
    LK --> BR
    VA -- "microphone frames" --> LI
    SP -- "sound to play" --> VA
```

---

## Known limits

- An early version. Run on a few Android phones, Android 8 to 17, with one PC and one relay.
- On Linux it has been tried on one system only: Ubuntu 24.04 with an X11 session. A Wayland session and other desktops are untried.
- The programs for the PC are not code-signed, and there is no installer. The app is signed with the author's key from 0.1.7 on; it cannot be installed over 0.1.6 or older, which were signed with a development key.
- Voice interruption needs a phone that removes its own echo. Others fall back to tapping.
- Words spoken over Hermes's voice are often misheard. An interruption stops Hermes reliably; a whole sentence spoken over it may not be understood.
- Recognition quality depends on the recognition service configured in Hermes or, for fast local recognition, the multilingual Whisper Base model.
- Local speech engines and voice profiles need a separate installation. The Windows OmniVoice loader requires a compatible NVIDIA GPU.
- Desktop relay hosting has been tested over loopback. Mobile data through a real router, dynamic DNS changes and private VPN routing still need field testing.
- The model of a chat is fixed once the chat has begun.
- With several PCs paired, the app is connected to one at a time. A task still running on another PC goes on, but the phone is not told when it ends.
- The relay learns which IDs talk and when. It cannot read content.
- No iOS app.

---

## Licence

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).

Third-party parts and their licences are listed in [ARCHITECTURE.md, section 13](ARCHITECTURE.md#13-third-party-components). The source of SpeexDSP's echo canceller is included unchanged under [third_party/speexdsp](third_party/speexdsp) with its own licence.

Caduceus Link is an independent project. It is not affiliated with Hermes Agent or its makers, nor with the makers of any model, model server or speech engine it can work with.
