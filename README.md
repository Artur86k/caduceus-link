# Caduceus Link

Talk to the AI agent on your own computer from your phone, anywhere: text, pictures, files and hands-free voice. Nothing of the conversation can be read outside your phone and your PC.

Caduceus is a private link between an Android phone and [Hermes Agent](https://github.com/NousResearch/hermes-agent) running on a home PC. It has three parts, and you run all three yourself:

| Part | Runs on | What it is |
|---|---|---|
| **Caduceus app** | Android phone, Android 8 or newer | Chat, pictures, files, voice conversation, notifications |
| **Caduceus Desktop** | the PC that runs Hermes | A small program in the system tray. It admits paired phones and passes their requests to Hermes |
| **Caduceus relay** | a small server with a public address | Introduces phone and PC and forwards sealed bytes between them. It cannot read them |

There are no accounts, no passwords and no service of ours in between. The only server is your own.

> **State.** This is a development version, 0.1.0-dev. It is used daily by its author on one PC, one relay and a handful of phones. There are no ready-made downloads yet: you build it from this source. Expect rough edges.

---

## Contents

- [How it fits together](#how-it-fits-together)
- [What the app can do](#what-the-app-can-do)
- [Why it is private](#why-it-is-private)
- [Kinds of chat](#kinds-of-chat)
- [Voice](#voice)
- [What you need](#what-you-need)
- [Build](#build)
- [Set up](#set-up)
- [What is in this repository](#what-is-in-this-repository)
- [Known limits](#known-limits)
- [Licence](#licence)

A deeper description of every layer is in [ARCHITECTURE.md](ARCHITECTURE.md). A clickable map of every interface is in [docs/connection-map.html](docs/connection-map.html).

---

## How it fits together

```mermaid
flowchart LR
    subgraph Phone["Your phone"]
        U["Caduceus app<br/>screens (Kotlin)"]
        C["Link core<br/>(Go, native library)"]
        U <--> C
    end
    subgraph VPS["Your server"]
        R["Caduceus relay<br/>one TCP port<br/>sees only sealed bytes"]
    end
    subgraph PC["Your PC"]
        A["Caduceus Desktop<br/>(the PC agent)"]
        H["Hermes Agent<br/>chats, tools, memory"]
        S["Model server<br/>local or cloud"]
        A -- "this PC only,<br/>one ticket per request" --> H
        H --> S
    end
    C -- "dials out" --> R
    A -- "dials out" --> R
    C <-. "end-to-end encrypted session" .-> A
```

A phone on a mobile network cannot reach a PC behind a home router, and the PC should not be open to the internet. So both sides dial **out** to a small relay that you control. The relay checks who is who, connects the two and copies bytes. The phone and the PC then set up their own encrypted session **through** it, with keys the relay never holds.

Caduceus talks to Hermes and to nothing else. Any model and any model server that Hermes can use will work. It was developed with a local model on the PC, and it works the same with a cloud model set up in Hermes.

The same picture as one column, from the model down to the screen:

<p align="center"><img src="docs/structure.svg" width="420" alt="On the PC the language model is loaded by an inference server, Hermes calls it, and Caduceus Desktop forwards requests to Hermes. Caduceus Desktop and the phone both dial out to a relay on your server. An end-to-end encrypted session runs from the phone to Caduceus Desktop, through the relay."></p>

### One request, step by step

```mermaid
sequenceDiagram
    participant Ph as Phone
    participant Re as Relay
    participant Ag as Caduceus Desktop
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

- **Chat with Hermes** as at the PC: streamed answers, the model's reasoning, tool activity, approvals and questions from Hermes.
- **Send pictures and files.** Pictures are shrunk on the phone. Text files, PDFs and anything else go to Hermes as attachments, up to 25 MB each.
- **Receive pictures and audio** that Hermes produced, and save them on the phone.
- **Talk hands-free.** The phone hears when you start and stop speaking, the PC turns speech into text, and the answer is read aloud while it is still being written. You can interrupt by voice.
- **Choose the model per chat.** A tap on the chat's title lists the models Hermes offers, marked local or cloud.
- **Choose the kind of chat**: with Hermes's memory, without it, straight to the model, or temporary. See [Kinds of chat](#kinds-of-chat).
- **Set the thinking level** per chat, rename, put away and erase chats, take a message back.
- **Get a notification** when a long task is done or Hermes needs an answer. No push service is involved.
- **Seven languages** for the app's own words: English, German, Spanish, French, Russian, Ukrainian, Chinese.

Caduceus Desktop on the PC:

- Shows the state of the link and of Hermes, and starts Hermes's background part when it is not running.
- Pairs a phone with a QR code, lists paired phones, renames and removes them.
- Installs or updates the relay on your server over SSH, or shows the steps to do it by hand.
- Can read answers aloud with a voice made on the PC ([Piper](https://github.com/OHF-Voice/piper1-gpl), optional, not included).
- Loads the local model as soon as you open the app on the phone, so the first answer does not wait for it.

---

## Why it is private

```mermaid
flowchart LR
    P["Phone"] -- "leg 1: Noise XK" --> R["Relay"]
    AG["Caduceus Desktop"] -- "leg 1: Noise XK" --> R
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
- **Pairing is the boundary.** The PC shows a QR code that is valid for ten minutes and holds a one-time secret. The phone scans it and from then on is admitted by its key alone. A paired phone can do in Hermes what you can do at the PC. A lost phone is removed in Caduceus Desktop.
- **Hermes is never exposed.** Its gateway stays on a loopback port of the PC. No Hermes credential leaves the PC.

### Nothing goes to a cloud service unless you allow it

Two switches in the app are off until you turn them on:

| Switch | While it is off |
|---|---|
| **Allow cloud models** | The model list shows local models only. If Hermes itself is set to a cloud model, the app asks before the first message and sends nothing until you agree |
| **Allow a voice from the internet** | Answers are read by a voice made on the PC, or by the phone's own offline voice. No text is sent to a speech service |

Speech recognition always runs on your PC, with the Whisper model set up in Hermes.

One limit lies in Hermes and not in the app: the model that reads pictures for Hermes's own tools is set once per Hermes profile, not per chat. A chat on a local model still sends a picture to a cloud service if that Hermes setting names one.

---

## Kinds of chat

```mermaid
flowchart TB
    APP["Caduceus app"] --> K{"Kind of chat"}
    K -- "Hermes chat" --> HM["Hermes, main profile<br/>tools, memory, skills"]
    K -- "Clean Hermes chat" --> HC["Hermes, profile 'clean'<br/>tools, no notes about you"]
    K -- "Temporary chat" --> HT["Hermes, profile 'clean', hidden<br/>erased from the PC when you leave"]
    K -- "Model only" --> MO["Model server on the PC<br/>Hermes never sees it"]
    HM --> MS["Model the chat runs on<br/>local or cloud"]
    HC --> MS
    HT --> MS
    MO --> LM["Local model"]
```

| Kind | Runs through | Kept where | Good for |
|---|---|---|---|
| Hermes chat | Hermes, with its tools, memory and skills | Hermes on the PC | Everyday work |
| Clean Hermes chat | Hermes's second profile, named `clean` | Hermes on the PC | Tasks that should not use, or add to, Hermes's notes about you |
| Model only | The model server on the PC, past Hermes | The phone only | A quick question to the bare model |
| Temporary chat | Hermes's `clean` profile, hidden from every list | Nowhere: erased when you leave it | Something you do not want kept |
| Temporary chat, model only | The model server on the PC | Nowhere | The same, without tools |

The clean and temporary kinds need a second Hermes profile named `clean`. You create it once in Hermes.

---

## Voice

<p align="center"><img src="docs/voice-turn.svg" width="420" alt="The phone's listener sends each finished phrase to Whisper on the PC. Hermes and the model write the answer. The phone cuts the answer into pieces and asks for each piece as speech, which comes back as MP3 and is played. A piece that is refused is spoken by the phone's own voice instead."></p>

**You speak.** The phone cuts what the microphone hears into phrases. Each finished phrase goes to the PC and is recognised while you are still talking. When you stop for about a second, the phrases are joined into one message.

**Hermes answers.** The answer is cut into sentences as it is written. Each piece is offered to a voice in this order:

```mermaid
flowchart LR
    T["A piece of the answer"] --> L{"Voice made on the PC<br/>has this language?"}
    L -- yes --> PCV["Piper on the PC<br/>0.2 to 0.6 s a piece"]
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
| **PC** | Windows, with [Hermes Agent](https://github.com/NousResearch/hermes-agent) installed and working. Tested with Hermes 0.23 |
| **Server** | Any small Linux server with a public address and one free TCP port (default 47900). The relay is a single file and uses a few megabytes of memory |
| **Phone** | Android 8 or newer |
| **To build** | Go 1.22 or newer. For the app also: JDK 17, the Android SDK (platform 36) and the Android NDK |
| **Optional** | `ffmpeg` and Piper on the PC, for the voice made on the PC |

Caduceus Desktop has its tray icon and autostart on Windows only. The agent without a window, `caduceus agent run`, is plain Go and builds on Linux and macOS, but has been run on Windows only.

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

# Caduceus Desktop for Windows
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

A small build to hand out, signed with your own key:

```sh
./gradlew :app:assembleRelease -Pslim=arm64-v8a
```

It is signed when `android/local.properties` has a line `signing.properties=/path/to/keystore.properties`, and that file names `storeFile`, `storePassword`, `keyAlias` and `keyPassword`. Without the line the build stays unsigned. Keep the key and that file out of the repository.

---

## Set up

```mermaid
sequenceDiagram
    actor You
    participant Srv as Your server
    participant PC as Caduceus Desktop
    participant Ph as Phone

    You->>PC: start Caduceus Desktop
    You->>PC: give the server's address and SSH login
    PC->>Srv: copies the relay, starts it, asks for an invite
    Srv-->>PC: invite: address, relay key, one-time token
    Note over PC,Srv: the PC is now registered with the relay
    You->>PC: "Pair a phone"
    PC-->>You: QR code, valid ten minutes
    You->>Ph: scan the code in the app
    Ph->>PC: first handshake with the one-time secret
    Note over Ph,PC: paired: from now on the phone's key is enough
```

### 1. The relay, the easy way

Start `caduceus-desktop.exe` on the PC, with `caduceus-linux-amd64` next to it. The window asks how to connect this PC to a relay. Choose **Install the relay on my server**, and give the server's address and an SSH login: root, or a user that may use `sudo` without a password. A password or a key file both work. Caduceus Desktop copies the relay over SSH, installs it as a service, opens the port and registers this PC. The password is used once and never stored.

### 1. The relay, by hand

On the server:

```sh
sudo install -m 755 caduceus-linux-amd64 /usr/local/bin/caduceus
sudo cp deploy/caduceus-relay.service /etc/systemd/system/
sudo systemctl enable --now caduceus-relay
# open TCP port 47900 in the firewall, then:
sudo caduceus relay invite --public YOUR.SERVER.ADDRESS:47900 --state /var/lib/caduceus
```

The last command prints an invite code that begins `cad-relay:`. Treat it like a password. Paste it into Caduceus Desktop under **Invite code**.

### 2. The PC

Caduceus Desktop now shows **Connected** and the state of Hermes. It finds the `hermes` command by itself, and starts Hermes's background part when needed. In **Preferences** you can let it start with Windows.

Without a window the same is done with:

```sh
caduceus agent init INVITE-CODE
caduceus agent run
caduceus agent pair          # shows the QR code in the terminal
```

### 3. The phone

Install the app, open it and scan the QR code that Caduceus Desktop shows under **Pair a phone**. The app says **Connected to** and the name of your PC. That is all.

To use the clean and temporary kinds of chat, create a second Hermes profile named `clean`.

### Trying it without a phone

The command line has a test client that plays the phone on a computer:

```sh
caduceus client pair CODE                    # the pairing code as text
caduceus client chat "What is 17 times 23?"
caduceus client forward                      # Hermes's gateway on 127.0.0.1:9120, through the link
```

---

## What is in this repository

```
cmd/
  caduceus/            command line: relay, agent, and test clients
  caduceus-desktop/    Caduceus Desktop for the PC
  libcaduceus/         the phone's native library (JNI entry points)
  aectest/             development tool for the echo canceller
internal/
  keys/  wire/         key pairs, both Noise legs, framing, pairing and invite codes
  relay/               the relay server
  agent/               the PC agent: relay link, pairing, phones, Hermes tickets, local voice
  client/  core/       everything the phone does that is not a screen
  bridge/              the single doorway between the app's screens and the core
  desktop/             Caduceus Desktop: control page, tray icon, autostart, relay installer
  aec/                 optional echo canceller (SpeexDSP), off by default
  e2etest/             tests that run relay, agent and client against a stand-in Hermes
android/               the app (Kotlin, Jetpack Compose) and the script that builds the native library
third_party/speexdsp/  the echo canceller's source, unchanged
deploy/                a systemd unit for the relay
docs/                  diagrams and the connection map
tools/                 helpers for testing against a real Hermes
```

One language, Go, covers the relay, the PC agent, Caduceus Desktop and the whole non-visual half of the phone app. The code that runs in the phone also runs in the command line test client, so most behaviour can be tested on a computer.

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

- A development version. Run on a few Android phones, Android 8 to 17, with one PC and one relay.
- Voice interruption needs a phone that removes its own echo. Others fall back to tapping.
- Words spoken over Hermes's voice are often misheard. An interruption stops Hermes reliably; a whole sentence spoken over it may not be understood.
- Recognition quality depends on the Whisper model chosen in Hermes.
- Piper and its voices have to be put in place by hand for now.
- The model of a chat is fixed once the chat has begun.
- The relay learns which IDs talk and when. It cannot read content.
- No iOS app.

---

## Licence

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).

Third-party parts and their licences are listed in [ARCHITECTURE.md, section 13](ARCHITECTURE.md#13-third-party-components). The source of SpeexDSP's echo canceller is included unchanged under [third_party/speexdsp](third_party/speexdsp) with its own licence.

Caduceus is an independent project. It is not affiliated with Hermes Agent or its makers, nor with the makers of any model, model server or speech engine it can work with.
