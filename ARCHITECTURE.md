# Caduceus Link: structure of the system

Caduceus Link connects an Android phone to Hermes on a PC. The phone and PC encrypt traffic end to end through a relay. Hermes may use local or external services according to its configuration.

This document describes every layer, from the language model on the PC to the app on the phone, and how they fit together. It is written for people who want to run, review or change the software.

Version 0.1.19 supports both an independent relay and a relay hosted inside Desktop. The server diagrams below show the first arrangement. With the embedded relay, Desktop connects to the listener over loopback while phones use the advertised address. See [relay options](docs/RELAY.md).

---

## 1. The layers at a glance

![The parts of the system and how they reach each other](docs/structure.svg)

The same picture as a graph:

```mermaid
flowchart LR
    subgraph PC["Your PC"]
        M["Language model<br/>(weights on disk)"]
        S["Strata<br/>inference server"]
        H["Hermes Agent<br/>sessions, tools, speech"]
        A["Caduceus Link Desktop<br/>(the PC agent)"]
        M --> S
        S -- "OpenAI-style API<br/>loopback only" --> H
        H -- "gateway API<br/>loopback only, ticket per request" --> A
    end
    subgraph VPS["Your server"]
        R["Caduceus Link relay<br/>sees only sealed bytes"]
    end
    subgraph Phone["Your phone"]
        C["Link core<br/>(Go, native library)"]
        U["App screens<br/>(Kotlin, Compose)"]
        C <--> U
    end
    A -- "outbound, encrypted" --> R
    C -- "outbound, encrypted" --> R
    C -. "end-to-end encrypted session" .- A
```

| Layer | Runs on | Made by | What it does | How the next layer reaches it |
|---|---|---|---|---|
| Language model | PC | model publisher | Produces the text | Loaded by the inference server |
| Strata | PC | third party | Runs the model, keeps conversation state so prompts are not read twice | OpenAI-style HTTP API on a loopback port |
| Hermes Agent | PC | third party | The agent: chats, tools, skills, memory, approvals, speech in and out | Gateway API on a loopback port, one single-use ticket per request |
| Caduceus Link agent | PC | this project | Keeps a link to the relay, admits paired phones, forwards their requests to Hermes | Encrypted session through the relay |
| Caduceus Link relay | your server | this project | Introduces phone and PC and passes sealed bytes between them | One TCP port (default 47900) |
| Caduceus Link app | phone | this project | Chat, pictures, voice conversation, notifications | n/a |

Caduceus Link itself consists of the last three rows. The model, Strata and Hermes are separate products. Caduceus Link only ever talks to Hermes, so any model and any inference server that Hermes can use will work. The reference setup this was developed on is a local model served by Strata.

### Why a relay

A phone on a mobile network cannot reach a PC behind a home router, and the PC should not be exposed to the internet. Both sides therefore dial out to a small server you control. The relay is deliberately dumb: it checks who is who, connects the two and forwards bytes it cannot read.

---

## 2. Layers on the PC that Caduceus Link builds on

### 2.1 Language model and Strata

- The model is a file of weights. Strata loads it and serves an OpenAI-style chat API on `127.0.0.1` (port 47831 in the reference setup).
- Strata keeps the state of recent conversations. A new request that begins like an earlier one reuses that state instead of reading the whole prompt again. With an agent prompt of about 12,000 tokens this is the difference between an answer that starts in half a second and one that starts after eight to ten seconds.
- Hermes is the one that talks to Strata in an ordinary chat. Caduceus Link itself asks Strata in two cases only: a "model only" chat, which goes past Hermes on purpose, and the wake-up call that has Strata load the model before a conversation.

### 2.2 Hermes Agent

Hermes is the agent runtime. Caduceus Link uses these parts of it:

| Part of Hermes | Used for |
|---|---|
| Gateway, JSON-RPC over WebSocket at `/api/ws` | Chats: create, list, resume, send a message, stop, approve, change settings of a chat |
| `POST /api/audio/transcribe` | Turning speech into text, with Hermes's local Whisper model |
| `POST /api/audio/speak` | Turning text into speech, with the speech service Hermes is set up for. The agent does not pass it on unasked: see 10.1 |
| `GET` / `PUT /api/config` | Reading and changing the voice and the conversation language |
| File endpoints | Sending pictures to a chat and fetching pictures and audio Hermes produced |

Two properties of the gateway shape the design:

- It listens on a loopback port that changes at every start.
- It accepts a request only with a single-use ticket.

Hermes ships a helper for programs that forward its port, `hermes gateway tickets --serve`. The Caduceus Link agent runs that helper and adds a ticket to every request. A paired phone therefore speaks plain HTTP and WebSocket through the encrypted link, and no Hermes credential ever leaves the PC. A ticket is made out for one profile of Hermes. Hermes keeps the chats of each profile apart, so a request for a file of a chat in another profile, such as a clean or a temporary chat, names that profile in its address, and the agent asks the helper for a ticket for it. The one WebSocket serves the chats of every profile.

The helper never starts Hermes. When it reports that no Hermes is running, for example after a restart of the PC, the agent runs `hermes gateway ensure`, the command Hermes has for this: it brings up the background part that the Hermes app would start, without the app's window, and does nothing when that part runs already. This takes about twenty seconds. A phone that asks in the meantime is told that Hermes is being started and tries again by itself. The agent also looks for Hermes as soon as it runs, so that Hermes is up before the first phone asks.

Tested with Hermes 0.23.

---

## 3. Trust and encryption

### 3.1 Two encrypted legs

```mermaid
flowchart LR
    P["Phone"] -- "leg 1: Noise XK" --> R["Relay"]
    AG["PC agent"] -- "leg 1: Noise XK" --> R
    P == "leg 2: Noise IK, end to end, carried through the relay as opaque bytes" ==> AG
```

| Leg | Pattern | Between | Purpose |
|---|---|---|---|
| Relay leg | `Noise_XK_25519_ChaChaPoly_BLAKE2s` | phone or agent, and the relay | The client proves who it is to the relay, and checks that it reached the right relay |
| End to end | `Noise_IK_25519_ChaChaPoly_BLAKE2s` | phone and agent | Everything Hermes and the phone say to each other. The relay holds none of these keys |

Every Noise message travels as a 2-byte length followed by the message. Inside the end-to-end session, [yamux](https://github.com/hashicorp/yamux) carries many independent streams, so several requests, a WebSocket and a file transfer can run side by side.

### 3.2 Identities

- Every party has one X25519 key pair, created on first start and stored only on that device.
- A party's public ID is a short text derived from its public key.
- There are no accounts and no passwords.

### 3.3 Who can see what

| | Relay operator | Network observer | Someone with the phone | Someone with the PC |
|---|---|---|---|---|
| Which PC and phone IDs talk, when, how much | yes | sizes and times only | n/a | n/a |
| Messages, pictures, voice | no | no | yes | yes |
| Hermes tickets or passwords | no | no | no | yes |

A paired phone can do in Hermes what you can do at the PC. Pairing is the security boundary, and a lost phone is removed in Caduceus Link Desktop.

### 3.4 Enrolling a PC with the relay

`caduceus relay invite` prints a code (`cad-relay:…`) that carries the relay's address, its public key and a one-time enrollment token. The PC agent is initialised with it. Caduceus Link Desktop can also install and enrol the relay over SSH, or show the manual steps.

### 3.5 Pairing a phone

1. Caduceus Link Desktop opens a pairing window (ten minutes by default) and shows a QR code. The code (`cad-pair:…`) carries the relay's address and key, the agent's public key and a one-time secret.
2. The app scans it. The phone now knows the relay and the agent before it sends a single byte.
3. In its first end-to-end handshake the phone presents the secret. The agent checks it inside the handshake, stores the phone's public key and closes the window.
4. From then on the phone is admitted by its key alone. The secret is never used again.

### 3.6 One phone, several PCs

A phone can be paired with more than one PC, each with a Hermes of its own, and each behind the same relay or another one. The app uses one of them at a time.

- **A pairing is a folder.** The phone makes a new key pair for every PC and keeps it, with the relay's address and both public keys, in a folder of its own. The PCs learn nothing about each other, and one PC cannot tell that the phone it sees is paired elsewhere.
- **Adding a PC** is pairing again, from the settings. The link to the PC in use stays up while the new code is used. A code of a PC that is paired already replaces that pairing and adds nothing: the app knows the PC by its short ID.
- **Going over to another PC** ends everything that ran for the one that is left: the link, a conversation, an answer being read. The core for the old PC reports nothing more, so a late event of the old PC cannot be taken for news of the new one. Then a core is made on the other folder and the link is started.
- **What is kept for each PC apart:** the models it offers, the model picked for new chats, the temporary chats still to be erased there, and the pictures and audio fetched from it. The settings of the app itself are the same for all PCs. Chats with the model alone live on the phone and are listed with every PC.
- **Choosing the PC:** in the settings, and at the top of the list of earlier chats, which then shows that PC's chats.
- **Notifications** name the PC their chat is on. Tapping one goes over to that PC first.
- **A limit:** only the PC in use is watched. A task that still runs on a PC that is left goes on there, but the phone is not told when it ends.

---

## 4. Life of a connection

```mermaid
sequenceDiagram
    participant Ph as Phone (link core)
    participant Re as Relay
    participant Ag as PC agent
    participant He as Hermes gateway

    Ag->>Re: Noise XK, hello "agent"
    Ag->>Re: allow [paired phone IDs], pairing open?
    Note over Ag,Re: control connection stays up, with pings

    Ph->>Re: Noise XK, hello "phone", wants agent X
    Re->>Ag: open (session id, phone ID)
    Ag->>Re: new connection, hello "data" (session id)
    Note over Ph,Ag: relay now only copies bytes

    Ph->>Ag: Noise IK handshake (pairing secret only the first time)
    Ag->>Ph: accepted, list of services
    Note over Ph,Ag: yamux streams inside the session

    Ph->>Ag: open stream to service "hermes"
    Ph->>Ag: plain HTTP or WebSocket
    Ag->>He: same request plus a fresh ticket
    He-->>Ph: answer, through agent and relay
```

- The agent refuses phones it has not paired with before anything is answered.
- A service is a name the agent maps to a local target. The target `@hermes` means "the Hermes gateway on this PC, wherever it listens right now".
- The phone keeps the link up with backoff, and reports its state (connecting, online, offline) to the screens.

---

## 5. What is in the repository

```
cmd/
  caduceus/            command line: relay, agent, and test clients (chat, say, listen, forward)
  caduceus-desktop/    Caduceus Link Desktop for the PC
  libcaduceus/         the phone's native library (JNI entry points)
  aectest/             development tool for the echo canceller
internal/
  keys/                key pairs, their text form, IDs
  wire/                both Noise legs, framing, protocol messages, pairing and invite codes
  relay/               the relay server
  agent/               the PC agent: relay link, pairing, phones, services, Hermes tickets
  client/              pairing and dialling from the phone side
  core/                everything the phone does that is not a screen (see section 6)
  bridge/              the single doorway between the screens and the core
  ws/                  a small WebSocket client that runs over any connection
  desktop/             Caduceus Link Desktop: local control page, tray icon, autostart, relay installer over SSH (Windows parts in *_windows.go, Linux parts in linux.go and tray_linux.py)
  aec/                 optional echo canceller (SpeexDSP), off by default
  e2etest/             tests that run relay, agent and client against a stand-in Hermes
android/               the app (Kotlin, Jetpack Compose) and the script that builds the native library
third_party/speexdsp/  the echo canceller's source, unchanged
deploy/                a systemd unit for the relay
docs/                  diagrams and the connection map
tools/                 helpers for testing against a real Hermes; release.sh builds what a release hands out
```

One language, Go, covers the relay, the agent, Caduceus Link Desktop and the whole non-visual half of the phone app. The same code that runs in the phone runs in the command line test clients, so most behaviour can be tested on a computer.

---

## 6. The phone app

### 6.1 Two halves

```mermaid
flowchart TB
    subgraph Kotlin["Kotlin, Jetpack Compose"]
        SC["Screens<br/>ChatScreen, OtherScreens, PairScreen, Scanner"]
        AM["AppModel<br/>state and rules of the app"]
        VA["VoiceAudio<br/>microphone, player, phone's own voice"]
        BG["Background<br/>notifications, foreground service"]
        LK["Link<br/>JSON requests, event flows"]
    end
    subgraph Go["Go, libcaduceus.so"]
        BR["bridge<br/>one JSON request in, one answer out"]
        CO["core<br/>link upkeep, Hermes calls, files"]
        LI["listener<br/>hands-free hearing"]
        SP["speech<br/>speaking in pieces"]
    end
    SC --> AM --> LK --> BR --> CO
    AM --> VA
    AM --> BG
    VA -- "microphone frames" --> LI
    SP -- "sound to play" --> VA
    CO --- LI
    CO --- SP
```

The native boundary is five functions that carry bytes: `call`, `nextEvent`, `nextAudio`, `pushAudio`, `pushPlayed`. Everything else is JSON through `call`.

### 6.2 The Go core

| File | Responsibility |
|---|---|
| `core.go` | Keeps the encrypted link up, one WebSocket to the Hermes gateway, request and answer matching, events, file upload and download |
| `listen.go` | Hands-free listener: finds speech in the microphone signal, cuts it into phrases, decides when the speaker's turn is over |
| `mishearings.go` | Drops phrases that speech recognition is known to invent from noise, in seven languages |
| `speech.go` | Cuts an answer into pieces, fetches each as compressed speech, keeps them in order, falls back to the phone's voice |
| `voicefit.go` | Knows which voice can read which script, and which languages the phone's own voice speaks |
| `voicepick.go` | Reads and changes Hermes's voice and conversation language |
| `played.go` | Measures whether the microphone hears the phone's own loudspeaker |
| `loudness.go` | Tells the speaker from what the phone leaves of its own voice, by how loud a sound is against the speaker's usual level |
| `rawchat.go` | A chat with the model alone, past Hermes (see section 10) |
| `wake.go` | Asks the PC to load the model when the app is opened |
| `suggest.go` | Asks the PC for messages the user might send next, and gives the request up when the model is wanted for something else |

### 6.3 Requests through the bridge

| Group | Operations |
|---|---|
| Set-up | `init`, `info`, `describe_code`, `pair`, `forget`, `start`, `stop`, `reconnect`, `state` |
| Several PCs | `use` (go over to the pairing in another folder), `pair_in`, `info_in`, `forget_in` |
| Hermes | `call` (any gateway method), `post`, `get_file`, `attach` |
| The model alone | `raw_chat`, `raw_stop`, `wake`, `suggest`, `suggest_stop` |
| Speech in | `transcribe`, `listen_start`, `listen_stop`, `listen_loud` |
| Speech out | `speak`, `speak_start`, `speak_text`, `speak_done`, `speak_stop`, `speak_mode`, `phone_voices` |
| Voice settings | `voice_get`, `voice_set`, `speech_language_set` |

### 6.4 The Kotlin half

| File | Responsibility |
|---|---|
| `MainActivity.kt` | Entry point, navigation between the screens, and what comes from outside: a tapped notification, something another app shares, the tile and the shortcuts |
| `AppModel.kt` | All state and rules: chats, sending, streaming answers, conversation mode, interruptions, settings |
| `ChatScreen.kt` | The chat: messages, tool activity, approvals, questions, input bar, conversation panel |
| `OtherScreens.kt` | List of earlier chats with its search, pins and files; Settings, divided into parts, with a search over all of them |
| `Outside.kt` | The tile "Talk to Hermes" in the phone's quick settings. It only opens the app, which then starts the conversation on screen |
| `PairScreen.kt`, `Scanner.kt` | Pairing by QR code (Camera2 and ZXing) or by pasted code |
| `Voice.kt` | Microphone, player, MP3 decoding, the phone's built-in voice, the filter that removes markup from spoken text |
| `Background.kt` | Notifications while Hermes works on something |
| `RichText.kt` | Renders answers: headings, bold, code, tables, formulas |
| `Math.kt` | Reads formulas in the notation of TeX and draws them with the phone's own fonts |
| `Theme.kt`, `Lang.kt` | Colours, and the language of the app's own words |
| `Save.kt` | Saves a picture or a file from a chat to the phone's storage |
| `Updates.kt` | Asks GitHub for the newest version when the user taps "Check for updates", and hands its address to the browser |
| `Diag.kt` | An optional recording of a voice conversation, for finding faults. Off unless the user starts it |
| `Link.kt`, `Native.kt` | The Kotlin side of the bridge |

---

## 7. How data flows

### 7.1 A text message

1. The app calls `prompt.submit` on the gateway.
2. Hermes sends the conversation to the inference server and streams back events: text as it is written, the model's reasoning, tool starts and results, requests for approval, questions.
3. The app shows them as they arrive and can stop the answer with `session.interrupt`.

### 7.2 A picture

The picture is shrunk on the phone, uploaded to the chat as a file, and named in the message. Hermes's vision helper looks at it on the PC. Pictures and audio that Hermes produces are fetched through the link and kept in the app's private storage.

### 7.2a A file of any other kind

A text, a PDF, a table or anything else goes the same road with a different end. The app copies the picked file into its own storage under its name and sends it with Hermes's `file.attach`. Hermes keeps it in its `attachments` folder and answers with a short reference, `@file:` and the place of the file. The app puts that reference in front of the user's words.

- A text file is read by Hermes itself and added to the message.
- Anything else stays on disk, and Hermes is told to open it with its tools.
- One file may be 100 MB at most, and one message carries six. A file travels as one WebSocket message, cut into pieces of 256 KB, so that a slow connection has a deadline per piece and not for the whole file. The app reads the file from disk as the pieces go out, so a large file does not take memory on the phone.
- A picture picked as a file still goes the way of pictures, so that the model sees it.
- Hermes stores the reference and what it read inside the message. When a chat is opened again the app shows the file's name and the user's words, and nothing else of that.
- A chat with the model alone takes no files: there is nobody to open them.

### 7.2b A temporary chat

A temporary chat is in no list and is erased when the user leaves it. The new-chat button offers two of them on a long press.

| Kind | Where it runs | What is left when it is left |
|---|---|---|
| Temporary chat | Hermes's second profile, the one without notes about the user. The chat is created with `hidden`, so no list shows it, on the phone or on the PC. | Nothing of the chat: the app deletes it with `session.mutate`, and asks the PC agent to delete the files sent to it (`POST /caduceus/forget`). Files Hermes made on its own during the chat stay on the PC. |
| Temporary chat, model only | Straight to the model | Nothing. It is never written down on the phone. |

- The app keeps a short note of each temporary chat it began on the PC. A chat that could not be erased, because the app was closed or the PC was out of reach, is erased at the next connection.
- The PC agent deletes only ordinary files that lie directly in Hermes's `attachments` and `images` folders, whatever path the phone names.

### 7.2c The model a chat runs on

Hermes can run each chat on a model of its own. The app shows the model under the chat's title, with a word on where it runs: local or cloud. A tap on the title opens the list.

- The list comes from Hermes's `model.options`: every provider Hermes is set up for, with its models, and the model Hermes uses when none is named. The app keeps the names and drops the rest.
- A model counts as local when its provider's address is the PC itself or a private address of the home network. Everything else counts as cloud.
- A pick goes into `session.create` as `model` and `provider`. It is remembered for the next new chats, apart for ordinary and for clean chats, since Hermes's two profiles may offer different models.
- A chat that has begun keeps its model. `session.create` and `session.resume` name it in `info`, and that is what the label shows.
- Cloud models are off until the user allows them in the settings. Until then the list holds local models only. If the model set in Hermes itself is a cloud model, the app asks before the first message goes out, and sends nothing until the user has agreed.
- When the chat on screen runs on a cloud model, the app does not ask the PC to load the local model.
- A chat with the model alone does not take part: it always goes to the model server on the PC.

One limit lies in Hermes, not in the app. The model that reads pictures for Hermes's own tools is set once per profile (`auxiliary.vision`), not per chat. A chat on a local model still sends a picture to a cloud service if that setting names one.

![One spoken turn, from the microphone to the loudspeaker](docs/voice-turn.svg)

### 7.3 Speaking to Hermes

```mermaid
flowchart LR
    MIC["Microphone<br/>16 kHz, 20 ms frames"] --> LIS["Listener<br/>speech or silence"]
    LIS -- "pause 0.5 s:<br/>phrase is complete" --> UP["Phrase sent to the PC<br/>as it is finished"]
    UP --> WH["Whisper on the PC<br/>speech to text"]
    WH --> FIL["Filter for known<br/>mishearings"]
    LIS -- "pause 1.1 s:<br/>turn is over" --> TURN["All phrases joined<br/>into one message"]
    FIL --> TURN --> HER["Hermes"]
```

- Phrases are recognised while you are still talking. When you stop, usually only the last one is outstanding.
- Speech recognition stays on your PC. No audio goes to a third party.
- What counts as speech follows the noise in the room and how quiet the phone's microphone is.
- If you add words after a pause while Hermes has not said anything yet, the earlier message is taken back and both parts are sent as one.

### 7.4 Hermes speaking

```mermaid
flowchart LR
    T["Answer text,<br/>as it is written"] --> CUT["Cut into pieces<br/>first ones short"]
    CUT --> FIT{"Can the chosen<br/>voice read this script?"}
    FIT -- yes --> TTS["Speech service through Hermes<br/>returns MP3"]
    FIT -- no --> PV["Phone's own voice"]
    TTS -- "refused twice" --> PV
    TTS --> Q["Ordered queue"]
    PV --> Q
    Q --> DEC["MP3 decoded on the phone"] --> SPK["Loudspeaker"]
```

- **Pieces.** The answer is cut into sentences. The first pieces are short so that speech starts early; later ones are whole sentences. Two pieces are prepared ahead of the one being played.
- **Compressed transport.** Each piece travels as the MP3 the speech service produced, about 6 KB per second of speech. The same speech as raw sound would be eight times as much.
- **A refused sentence does not stop the answer.** Speech services sometimes return nothing for a sentence. The piece is tried once more, then handed to the voice built into the phone, and the next piece continues normally.
- **Voice and language need not match.** A voice returns nothing for text in a script it cannot read, for example an English voice given Russian. The core knows this from the voice's name and the letters of the text and sends such pieces straight to the phone's voice.
- **The phone's own voice for everything** is a setting. It starts within a fraction of a second and needs no speech service.
- **A voice made on the PC** is a setting of Caduceus Link Desktop. See 10.1.

### 7.5 Interrupting

| What the microphone hears while Hermes speaks | What happens |
|---|---|
| A sound | Speech is held at once |
| Words, a second sound, or sound that goes on while held | Hermes stops for good |
| One or two words | Hermes stops and listens; nothing is sent |
| A longer sentence | It is sent as the next message |
| Nothing recognisable, then silence | Speech resumes where it was |

To be interrupted by voice, the phone must not take its own loudspeaker for the user. The app uses the phone's echo-removing microphone, and at the start of every answer it measures whether that works on this phone. On phones where it does not, the microphone is closed while Hermes speaks and you interrupt by tapping.

### 7.6 Notifications

While Hermes works on something you sent, a small foreground service keeps the link alive. You are told when the answer is ready, when Hermes needs your approval or has a question. When nothing is running, no connection is kept. There is no push service and no third-party server.

---

## 8. Gateway methods the app uses

| Method | Purpose |
|---|---|
| `session.create`, `session.list`, `session.resume`, `session.detach` | Chats |
| `prompt.submit`, `prompt.cancel`, `session.interrupt` | Sending and stopping |
| `session.mutate` with `reasoning`, `rewind`, `rename`, `archive`, `delete` | Thinking level, taking a message back, naming a chat, putting a chat away, erasing it |
| `image.attach_bytes`, `file.attach` | Sending a picture, sending any other file |
| `model.options` | The models Hermes offers, for the list in 7.2c |
| `approval.respond`, `clarify.respond` | Answering Hermes's requests |
| Events `message.delta`, `reasoning.delta`, `tool.start`, `tool.complete`, `approval.request`, `clarify.request`, `message.complete`, `session.info` | What Hermes is doing |

A change to a chat is accepted only from a caller that knows the chat's current revision. The app retries with the fresh numbers Hermes returns when it was out of date.

When a long task fills the model's memory, Hermes replaces the earlier part of the chat with a summary and stores it as a message of the user that begins `[CONTEXT COMPACTION`. The app shows one grey line in its place and does not count it as something the user said.

---

## 9. Where settings live

| Setting | Stored in | Note |
|---|---|---|
| Pairing, keys | Phone and PC, each its own | Never leave the device. A phone has one key for each PC it is paired with |
| The paired PCs and which is in use | Phone | See 3.6 |
| Language of the app, theme, colour, size of the text, size of the buttons and the message field | Phone | The text size multiplies the one set in the phone |
| Pinned chats | Phone, for each PC apart | Hermes knows nothing of them |
| Hands-free, interrupt by voice, pause length, phone's own voice, notifications | Phone | |
| Thinking level | The chat, in Hermes | Per chat |
| Model of a chat | The chat, in Hermes | Per chat, fixed once the chat has begun. The pick for new chats is kept on the phone, for each PC apart |
| Allow cloud models | Phone | Off until the user turns it on: see 7.2c |
| Allow a voice from the internet | Phone | Off until the user turns it on: see 10.1 |
| Hermes's voice | Hermes on the PC | Changed from the app through `/api/config`; also applies at the PC. Used only when a voice from the internet is allowed |
| Language of voice conversations | Hermes on the PC | Tells speech recognition which language to expect |

---

## 10. Caduceus Link Desktop

Caduceus Link Desktop is the PC agent with a control window:

- It serves a page to this PC only and shows it in a window of its own (on Windows; see below) or in a browser window without browser controls. Every request must carry a secret that is made fresh at each start, must be addressed to `127.0.0.1` and must not come from another web page.
- It shows the state of the link and of Hermes, opens pairing and shows the QR code, lists paired phones, renames and removes them.
- It can install the relay on a server over SSH, or show the steps to do it by hand. Once the PC is registered, the same form updates or repairs the relay on that server without touching the registration or the pairings. The server address, user name and port are remembered; the password never is.
- The window has five parts: Overview, Phones, Relay, Preferences, Log and about. Every setting has a short instruction under it, which one button hides or shows.
- Its icons are made from one picture: the tray icon, the window icon, and `caduceus.ico`. `tools/mkres.sh` turns `caduceus.rc` into the `.syso` file that gives the Windows program file its icon, name and version; the name is what the taskbar shows.
- On Windows the window is the program's own (`ownwindow_windows.go`). The page is drawn by WebView2, reached through `go-webview2`, inside a plain Win32 window. That window lives in a second process, the same program started with `--window`, which reads the page's address and key from the settings folder instead of the command line. The process that serves the phones never draws: a fault in the window cannot stop it, and when the window is closed the process ends and nothing of the browser part stays in memory. The browser part runs with `--disable-gpu`, because a PC that runs a language model needs all its video memory. Reload, developer tools and the other browser keys are switched off. A window that fails within its first 20 seconds, and a PC without WebView2, get the page in a browser window, as on Linux. The window's place and size are remembered in `window-place.json`.
- It lives in the system tray and can start with Windows.
- On Linux the same is done with what a desktop installation has. A menu entry (from the package, or written for the user when the program runs unpacked) and the window class `caduceus-link-desktop` give the window its own icon in the dock, although a Chromium-type browser draws it. The icon in the top bar is a StatusNotifierItem with a two-line menu, served over D-Bus by a small Python helper kept inside the program. Starting at login is a file in `~/.config/autostart`. Messages and the file dialog are `zenity`. Each of these is left out quietly where its tool is missing.
- It lets a phone talk to the model alone. For a chat of the kind "model only" the app sends the whole conversation to `POST /caduceus/model/chat`. The agent answers this itself: it finds the model server in Hermes's settings and, only if that server is on the same PC or in the network at home (a private address, or a name that ends in `.local`), passes the conversation on and streams the answer back. The app names the model picked in it for new chats, and the agent takes that one when Hermes has it in its settings as such a model; a pick in the cloud is not obeyed. Without such a pick, and when the model Hermes uses by default is a cloud one, the agent takes the first such model server that Hermes has in its settings and that answers, those on the same PC before those in the network at home. A cloud model is never used for such a chat. Hermes never sees such a chat, and it is kept on the phone only.
- It wakes the language model early. When the app is opened on a phone, it sends `POST /caduceus/wake`, which the agent answers itself and never passes to Hermes. The agent reads from Hermes's settings which model server Hermes uses and, only if that server is on the same PC or in the network at home, asks it for a single word, which makes it load the model. The app also says which model the chat on screen needs: the one picked in the app, or the model alone. That model is woken when it is on the same PC or in the network at home, also when the model Hermes uses by default is a cloud one. The phone is told how long that took; while it is still loading, the app shows this and says it aloud.

- It suggests what to send next. When an answer is complete and the user has turned this on, the app sends the user's last message and the answer to `POST /caduceus/model/suggest`. The agent answers this itself, in `suggest.go`: it asks the model that wrote the answer for a few short messages the user might send next, with thinking switched off, and returns them as a list. Hermes never sees the request, so nothing is added to the chat. Only a model on the same PC is asked: when the chat runs on a cloud model the list comes back empty, nothing is sent anywhere, and no local model is loaded in its place. The request ends when the phone hangs up, which it does the moment the user sends a message, so the model is free for it at once. A model server that keeps one prompt in memory reads the chat's prompt again on the next turn; one that parks conversations does not.
- It checks the setup. `POST /caduceus/setup` is answered by the agent itself, in `setup.go`. It reads Hermes's settings, asks each model server of the user's own for its list of models, asks Hermes's ticket helper for a ticket of the profile `clean` to learn whether that profile exists, and looks for the local voice. The answer is a list of lines, each with a state (`ok`, `warn`, `fail`), what was found and what to do. Nothing is sent to a model. `POST /caduceus/model/default` tells which model a profile uses and whether it runs at home; the app uses it to mark Hermes's own model as local when Hermes lists it under a built-in provider, and to say that the profile `clean` is missing before the first message of a clean or temporary chat, which Hermes would otherwise take and never answer.
- It tells the phone how the model is doing. While the model dialog is open in the app, the app sends `POST /caduceus/model/status` every few seconds. The agent answers this itself, in `about.go`: only if the chat's model server is on the same PC, it reads what the server says about itself (`/v1/models`, and where they exist Strata's `/api/serving` and `/api/native`, Ollama's `/api/ps` or llama.cpp's `/slots`) and asks `nvidia-smi` for the memory of the graphics cards. These are questions about the server's state. Nothing is sent to the model, so the conversation the user is in is not disturbed.
- It tells the phone its version, with `POST /caduceus/about`. The app compares it with its own and says so when the PC program is older. A Desktop from before 0.1.10 does not know this request, and the app takes that as "older" too.
- It checks for a newer version when the user presses the button for it (`update.go`). It asks GitHub for the newest release, only then, and can open the release page in the default browser. It downloads nothing by itself.

The same agent can be run without a window with `caduceus agent run`.

### 10.1 Who reads an answer aloud

**No text leaves the user's own devices for the sake of a voice unless the user allowed it.** Hermes speaks through a speech service, by default one on the internet, so Hermes's voice is off until the setting **Allow a voice from the internet** is turned on in the app. Each piece of an answer is offered in this order:

1. **The voice made on the PC**, when it has a voice for the language of the piece.
2. **Hermes's voice**, only when the user allowed it.
3. **The phone's own voice.** It is kept to voices that need no network.

The agent keeps the rule on the PC side as well. It never passes a request for speech on to Hermes by itself:

| Path | Who answers |
|---|---|
| `POST /caduceus/speak` | The local voice and nobody else. The answer is sound, or `{"none": "off"}`, `"language"`, `"empty"` or `"failed"`. |
| `POST /caduceus/speak/hermes` | Passed on to Hermes's `/api/audio/speak`. The app asks here only when its user allowed Hermes's voice. |
| `POST /api/audio/speak` and other paths that begin so | Hermes's own path, as apps before this rule asked. The local voice answers when it can; otherwise the request is refused with 403 and not passed on. |
| `GET /caduceus/voice` | Whether the local voice is on, and its languages. |

An app that meets an agent from before these paths gets 404 for them: it then has no local voice, and asks Hermes's voice at Hermes's own path if its user allowed that voice.

### 10.2 The voice made on the PC

With the setting **Make the voice on this PC** in Caduceus Link Desktop the agent reads the answers itself. Measured on the test PC through the relay: 0.2 to 0.6 seconds for a piece, also while the model is writing, against two to three seconds for the default voice of Hermes.

- **The engine is Piper**, a separate free program that runs on the processor. It is not part of Caduceus Link. It lives in the folder `voice` next to the agent's settings: a Python environment `venv` with the package `piper-tts`, and the voices in `voices`, one `.onnx` and one `.onnx.json` file each, named like `ru_RU-irina-medium`.
- **One helper stays running.** The agent starts `voice_worker.py` (kept inside the agent and written to that folder) once. It holds the voices in memory and takes requests on its standard input: a line of JSON in, a line of JSON and the raw sound out. The agent packs the sound as MP3 with `ffmpeg` when that is installed, 24000 samples a second and one channel like the default voice of Hermes, and sends it as WAV otherwise.
- **The language of each piece is found out first** (`voicelang.go`). A voice given text in another language does not fall silent: it reads the foreign words by its own rules, and the result cannot be understood. The kind of letters tells Russian, Ukrainian, Chinese, Japanese and so on apart. Languages in Latin letters are told apart by their commonest little words and their own letters: English, German, French, Spanish, Italian, Portuguese, Dutch, Polish, Turkish. A name or a number has no language of its own and is read in the language spoken last.
- **A language without a voice here is not read here.** The answer is `none`, and the phone goes down its list.
- **Foreign words inside a sentence get the voice of their language**, when there is one: in "Я запустил Docker на Windows" the Russian voice reads the Russian words and the English voice the two names. The helper joins the parts into one sound and cuts the silence between them short.
- **Text is cleaned for the ear** in the helper: formatting marks, web addresses and little pictures are left out.
- **Limits.** Piper and its voices have to be put into the folder by hand for now. A piece is made whole before it is sent.

---

## 11. Languages

The app's own words are written in English in the code and wrapped in one function. A translation is one file, `android/app/src/main/assets/lang/CODE.json`, mapping each English phrase to the phrase in that language. A missing phrase is shown in English. Included: English, German, Spanish, French, Russian, Ukrainian, Chinese.

The language of the app, the language you speak to Hermes and the voice Hermes answers with are three separate choices.

---

## 12. Building and testing

| Part | How |
|---|---|
| Relay, agent, command line | `go build ./cmd/caduceus` |
| Caduceus Link Desktop (Windows) | `go build -ldflags "-H=windowsgui" ./cmd/caduceus-desktop`; after a change of version, `tools/mkres.sh` first |
| Phone native library | `android/build-native.sh` (Go with cgo and the Android NDK, built as a shared library) |
| App | Gradle, `:app:assembleDebug` |
| App, to publish | Gradle, `:app:assembleRelease -Pslim=arm64-v8a`: small, not open to a debugger, and signed with the key that `local.properties` names under `signing.properties`. Without that entry the build stays unsigned. A phone that holds a debug build has to remove the app first, because the signature differs |
| Tests | `go test ./...` |

Test tools that need no phone:

- `caduceus client chat` holds a chat through the full link.
- `caduceus client say` speaks a text through the app's speaking code and reports the time to the first sound, the data received and any silence a listener would hear.
- `caduceus client listen` feeds a recording to the hands-free listener at the speed of speech.

---

## 13. Third-party components

| Component | Used for | Licence |
|---|---|---|
| flynn/noise | Noise handshakes and transport | BSD 3-Clause |
| hashicorp/yamux | Streams inside a session | MPL 2.0 |
| golang.org/x/crypto | Cryptographic primitives, SSH for the relay installer | BSD 3-Clause |
| mdp/qrterminal | QR code in the terminal | MIT |
| jchv/go-webview2, jchv/go-winloader | The program's own window on Windows | MIT |
| WebView2Loader.dll (Microsoft), inside go-webview2 | Finds WebView2 on the PC | BSD 3-Clause |
| ZXing core | Reading the QR code on the phone | Apache 2.0 |
| AndroidX, Jetpack Compose, Kotlin coroutines | The app's screens | Apache 2.0 |
| SpeexDSP | Optional echo canceller | BSD 3-Clause |
| Piper (`piper-tts`), not included | Optional voice made on the PC, run as a separate program | GPL 3.0 or later |
| Piper voices, not included | Voices for it; each voice has its own terms | see each voice's model card |

Caduceus Link itself is under the Apache License 2.0: see `LICENSE`. Please check each licence text before a release.

---

## 14. State and known limits

- This is a development version. It has been run on four Android phones, Android 8 to 17, with one PC and one relay.
- Decoding compressed speech on the phone is new and has so far been checked on the PC side only.
- Voice interruption needs a phone that removes its own echo. Of the phones tried, the newest did and two older ones did not; those fall back to tapping.
- Words spoken over Hermes's voice arrive clipped and are often misheard. An interruption stops Hermes reliably; a whole sentence spoken over it may not be understood.
- Recognition quality depends on the Whisper model chosen in Hermes. The smallest model is weak in some languages.
- The free speech service refuses sentences now and then, more often at some hours and for some voices. The phone's own voice covers those.
- The first answer in a new chat can be late by eight to ten seconds when the inference server has to read the agent's prompt again.
- The relay learns which IDs talk and when. It cannot read content.
- A phone paired with several PCs is connected to one of them at a time.
- iOS is not supported.
