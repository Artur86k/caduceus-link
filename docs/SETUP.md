# Setting up the whole set, from the model to the phone

The [README](../README.md) tells you how to install the three parts of Caduceus Link. This guide covers everything around them as well: the language model, Hermes Agent and the settings that make the parts work together. Follow it from top to bottom on a PC that has none of it yet. Every step ends with a check, so you know it works before you go on.

This walkthrough uses a separate Linux relay and was tested with Hermes Agent 0.23 on Windows 10 and Ubuntu 24.04. In Caduceus Link 0.1.18 you can also choose **Run the relay on this PC (no server)** and follow the [Desktop hosting steps](RELAY.md#b-the-relay-on-the-pc-with-a-fixed-public-address) in place of server installation.

## What you end up with

```mermaid
flowchart LR
    PH["Phone<br/>Caduceus Link app"] <-->|"sealed"| RL["Your server<br/>Caduceus Link Relay"]
    RL <-->|"sealed"| CD["PC<br/>Caduceus Link Desktop"]
    CD --> HG["PC<br/>Hermes Agent"]
    HG --> MS["Model server<br/>on the PC, or a cloud model"]
    CD -. "model only chats, wake-up" .-> MS
```

| Part | Runs on | You set it up in |
|---|---|---|
| A language model and its server | The PC (best), another computer at home, or a cloud service | [Step 1](#step-1-a-model) |
| Hermes Agent | The PC | [Step 2](#step-2-hermes-agent) |
| Caduceus Link Desktop | The same PC as Hermes | [Step 3](#step-3-caduceus-link-desktop-and-the-relay) |
| Caduceus Link Relay | A small Linux server with a public address | [Step 3](#step-3-caduceus-link-desktop-and-the-relay) |
| Caduceus Link app | The Android phone | [Step 4](#step-4-the-phone) |

Hermes Agent and Caduceus Link Desktop must be on the same computer: Desktop reaches Hermes on that computer only. The model server is the one part that may live elsewhere.

---

## Step 1. A model

Hermes needs a language model. Where that model runs decides what the app can do. The settings for Strata, llama.cpp, Ollama and LM Studio, and every request that goes to the model server, are in [CONNECTIONS.md](CONNECTIONS.md).

| Where the model runs | Hermes chats | "Model only" chats | Model loaded when the app opens |
|---|---|---|---|
| A model server on the same PC as Hermes | Yes | Yes | Yes |
| A cloud model as Hermes's default, and a model server on the same PC listed in Hermes too | Yes, on either | Yes, on the local one | Yes, for a local model picked in the app and for "model only" chats |
| A model server on another computer at home, from 0.1.14 | Yes | Yes | Yes |
| A cloud model only | Yes, after you allow cloud models in the app | No | Not needed |

A "model only" chat goes past Hermes straight to the model server, and Caduceus Link never sends such a chat to a cloud service. That is why it needs a model server on the same PC or, from version 0.1.14, on another computer of the network at home: one with a private address such as `192.168.x.x` or `10.x.x.x`, or a name that ends in `.local`. Such a server gets the chat without a key, so it must be one that asks for none.

**A model server on the PC.** Any server that speaks the OpenAI chat API will do. Caduceus Link was tried with [Strata](https://github.com/Niko1221/Strata); Ollama and the server of llama.cpp speak the same API. Start it the way its own instructions say, load a model, and note three things: the address (for example `http://127.0.0.1:11434/v1` for Ollama), the exact name of the model, and how many tokens of context it is loaded with.

Leave the server listening on `127.0.0.1` unless another computer has to use it. A model server that listens on the network can be used, and with some servers also controlled, by every device that reaches it. If you open it, set an API key in the server or limit the port in the firewall.

**Check.** On the PC, with your server's port:

```sh
curl http://127.0.0.1:PORT/v1/models
```

The answer lists the model by the name you noted. An empty list means that no model is loaded.

---

## Step 2. Hermes Agent

### Install it

Use the installer from the [Hermes Agent](https://github.com/NousResearch/hermes-agent) project. At the time of writing:

```sh
# Linux, macOS
curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash
```

```powershell
# Windows, in PowerShell
iex (irm https://hermes-agent.nousresearch.com/install.ps1)
```

Open a new terminal afterwards, so that the `hermes` command is found.

### Give it the model

The interactive way is `hermes model`: it asks for the provider, the address and the model.

The same by hand, for a model server on the PC. Put your own values in place of `PORT`, `MODEL-NAME` and `CONTEXT`:

```sh
hermes config set model.default MODEL-NAME
hermes config set model.provider custom:my-server
hermes config set model.base_url http://127.0.0.1:PORT/v1
hermes config set model.api_mode chat_completions
hermes config set model.context_length CONTEXT
```

Then open Hermes's settings file, whose place `hermes config path` prints, and make sure it has an entry for the server under `custom_providers`. Add it if it is missing:

```yaml
custom_providers:
  - name: My server
    base_url: http://127.0.0.1:PORT/v1
    model: MODEL-NAME
    api_key: no-key-required
    api_mode: chat_completions
```

The name after `custom:` is the entry's name in small letters, with a hyphen in place of every space. A server that wants no key still needs some text in `api_key`.

This entry matters to Caduceus Link in two ways:

- From 0.1.15 Desktop also reads the servers that Hermes keeps under `providers`, where Hermes's own window puts a custom endpoint, and every model in a server's `models` list, not the `model` line alone.
- The app's model list offers the models of the servers listed here, next to those of the cloud providers set up in Hermes.
- A "model only" chat uses the model you picked in the app for new chats (tap the title of a new chat), when that model is in this list and on the same PC or in the network at home.
- With no such pick, and when Hermes's default is a cloud model, "model only" chats and the wake-up use the first server in this list that has a `model` named and answers: those on the same PC are tried first, then those in the network at home. Put the server you want first, or pick the model in the app.

For a cloud model, run `hermes model` and choose the provider. Hermes asks for the key itself.

**Check.**

```sh
hermes -z "What is 17 times 23? Answer with the number only."
```

It prints `391`. If it does not, settle that in Hermes before you go on: `hermes doctor` shows what is missing.

### A second profile for clean and temporary chats

The kinds "Clean Hermes chat" and "Temporary chat" run in a Hermes profile named `clean`, which holds no notes about you. Create it once and give it a model:

```sh
hermes profile create clean
hermes -p clean model
```

Without this profile the other kinds of chat still work.

### Keep speech on the PC

What you say is turned into text by Hermes. To have that done on the PC and not by a service, set this in Hermes's settings file:

```yaml
stt:
  provider: local
```

### Pictures

The model that reads pictures for Hermes's own tools is set once for each Hermes profile, not for each chat. If that setting names a cloud service, a picture goes there even from a chat on a local model. Look at it in the settings file if that matters to you.

---

## Step 3. Caduceus Link Desktop and the relay

This is described in full in the README, and [DESKTOP.md](DESKTOP.md) walks through one finished setup with every value filled in. In short:

1. **Install Caduceus Link Desktop** on the PC that runs Hermes: [Install from a release](../README.md#install-from-a-release).
2. **Connect it to a relay** on your server. Desktop installs the relay for you over SSH, or you do it by hand: [Set up, 1](../README.md#1-the-relay-the-easy-way). The server needs TCP port 47900 open. Without a server, the PC can carry the relay itself when your home connection has a public address: [RELAY.md](RELAY.md).
3. **Let it find Hermes.** It looks for the `hermes` command by itself and starts Hermes's background part when needed: [Set up, 2](../README.md#2-the-pc). You do not start Hermes's window for this, and you configure nothing in Hermes for Caduceus Link.
4. **Optional:** let it start with the PC, in **Preferences**, and let the PC make the voice: [Set up, 5](../README.md#5-optional-the-voice-made-on-the-pc).

**Check.** The window shows two green dots: **Connected to** with the address of your relay, and **Hermes** with "Running on this PC". The log file `desktop.log` in the settings folder then has the lines "connected to relay" and "found the Hermes gateway".

---

## Step 4. The phone

1. Install the app from the `.apk` file of the release.
2. In Caduceus Link Desktop choose **Pair a phone**, and scan the QR code with the app. The code is valid for ten minutes.
3. The app says **Connected to** and the name of your PC.

Then set the app to your taste:

| What | Where in the app |
|---|---|
| The model of new chats | Tap the model's name under the title. **As set in Hermes** follows Hermes's default. Each model is marked **local** or **cloud** |
| Cloud models | Off at first. The app asks **Use a cloud model?** before the first message to one, or switch on **Allow cloud models** in **Settings** |
| The kind of chat | Press and hold the **New chat** button: Model only, Temporary chat, Temporary chat, model only |
| How hard the model thinks | The lamp button next to the message field |
| Reading answers aloud | The speaker button at the top. A voice from the internet stays off until you allow it in **Settings** |
| Another PC | **Settings**, **PCs**, **Add a PC**: [Set up, 4](../README.md#4-another-pc) |
| The size of text, buttons and the message field | **Settings**, **Appearance** |
| A conversation with one tap | **Settings**, **Hands-free conversation**, **Add the tile**, or press and hold the app's icon |
| Finding a setting | The search field at the top of **Settings** |

A model counts as local when its server's address is the PC itself or an address of a home network. So a model server on another computer at home is shown as local too.

---

## Step 5. Check the whole chain

Do these on the phone, away from the PC if you can, on mobile data.

| Try | You should see |
|---|---|
| Open the app after the PC was idle for a while | "The model is loading on the PC" with a count of seconds, then nothing: the model is ready |
| Ask "What is 17 times 23?" in a new chat | 391. The first answer of a chat takes a few seconds longer, because Hermes sends its instructions along |
| Ask for something Hermes needs a tool for, such as the name of the computer | A line like "Running a command", then the answer |
| Hold **New chat**, choose **Model only**, ask anything | An answer within a second or two once the model is loaded |
| Hold **New chat**, choose **Temporary chat**, ask anything | An answer. The chat is in no list afterwards |
| Tap **Read aloud** under an answer | The answer is spoken |
| Tap **Start a conversation** and speak | Your words appear as text, the answer is spoken |

---

## When something does not work

Start with the **Setup check**: a page of that name in the Desktop window, and **Settings**, **Setup check** in the app, from version 0.1.16. It looks at the relay, Hermes, the model servers, the kinds of chat, speech and the voice, and says for each what is wrong and how to put it right. The table below covers what it cannot see.

| What you see | Why | What to do |
|---|---|---|
| The app connects and drops again every few seconds | Caduceus Link Desktop runs, but Hermes does not answer on the PC | Look at the **Hermes** line in the Desktop window: it names the reason. Run the check of Step 2 on the PC |
| "Hermes Agent was not found on this PC" | The `hermes` command is in none of the usual places | Install Hermes, or write its full path as `"hermes_command"` into `agent.json` in Desktop's settings folder and start Desktop again |
| "Hermes was not running on the PC and is being started. Try again in half a minute" | Desktop is starting Hermes's background part | Wait and send again |
| "Hermes has no model in its settings that runs on this PC or in the network at home, so there is no model to talk to directly" | A "model only" chat, and Hermes lists no model server with a model named for it at `127.0.0.1`, `localhost` or a private address of the home network | Add the `custom_providers` entry of Step 2, with the server's address. A Desktop older than 0.1.14 takes a server on the same PC only: update it |
| "no model server on this PC or in the network at home answers, so there is no model to talk to directly" | The model server is listed in Hermes but is not running | Start the model server |
| The first answer after a pause takes half a minute or more | The model server had put the model away and loads it again | Normal for the first question. From 0.1.6 the app asks for the model when it opens; both the app and Desktop must be 0.1.6 or newer for that |
| The app asks **Use a cloud model?** | The chat would run on a cloud model: Hermes's default is one, or you picked one | Agree, or tap the model's name and pick a local one |
| A model is missing from the app's list | The list holds the models of the providers set up in Hermes | Add the server to `custom_providers` as in Step 2, wait two minutes and open a new chat |
| Clean and temporary chats fail, other chats work | There is no Hermes profile named `clean`, or it has no model. Before 0.1.16 the app gave no answer and no reason; from 0.1.16 it says so | See "A second profile" in Step 2 |
| Hermes's own model is marked **cloud** although it is your server | Hermes lists it under one of its built-in providers, such as "LM Studio", and gives the app no address for it | Update the app and Desktop to 0.1.17: Desktop reads the address from Hermes's settings file |
| From another computer the model server says the model is not loaded, while it works on the PC | The request reaches another copy of the server, or the server refuses other computers | Make sure one copy runs, and that it listens on the network address |
| The phone cannot pair | The code is older than ten minutes, or the PC is not connected to the relay | Choose **Pair a phone** again. Check that Desktop shows **Connected** |

---

## Where the settings are

| What | Windows | Linux |
|---|---|---|
| Hermes's settings | `%LocalAppData%\hermes\config.yaml` | `~/.hermes/config.yaml` |
| Hermes's `clean` profile | `%LocalAppData%\hermes\profiles\clean\config.yaml` | `~/.hermes/profiles/clean/config.yaml` |
| Caduceus Link Desktop: settings, this PC's key, paired phones, `desktop.log` | `%AppData%\caduceus` | `~/.config/caduceus` |
| The relay's state on the server | | `/var/lib/caduceus` |

Do not copy Desktop's settings folder from one PC to another: two PCs with one key push each other off the relay.
