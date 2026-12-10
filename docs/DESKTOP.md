# Caduceus Link Desktop on a home PC: a worked example

This page installs and configures Caduceus Link Desktop the way it runs on the author's home PC. The [README](../README.md) and the [whole-chain guide](SETUP.md) explain every choice; this page makes the choices for you and gives the exact values. Follow it from top to bottom and you get the same setup.

It describes version 0.1.17 on Windows 10 or 11. Linux differs in the paths only; they are in the last table.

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
2. **You have a server for the relay**: any small Linux server with a public address, an SSH login (root, or a user with `sudo` without a password) and TCP port 47900 free. If a relay of yours runs already, have its invite code ready; it begins `cad-relay:`.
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

**The first PC, no relay yet**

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
