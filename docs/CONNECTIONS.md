# The connections on the PC: Hermes and the model server

This page describes, request by request, how Caduceus Link Desktop talks to Hermes Agent, how Hermes talks to the model server, and how Desktop talks to the model server directly. It ends with the settings for the common model servers: Strata, llama.cpp, Ollama and LM Studio.

The link between the phone and the PC is not covered here; it is in [ARCHITECTURE.md](../ARCHITECTURE.md). The step-by-step setup is in [DESKTOP.md](DESKTOP.md) and [SETUP.md](SETUP.md).

This guide covers the Hermes Agent 1.0 connections used by Caduceus Link 0.1.18.

## The three connections

```mermaid
flowchart LR
    PHONE["Phone<br/>through the encrypted link"] --> DESK
    subgraph PC["The PC"]
        DESK["Caduceus Link Desktop"]
        HELP["Ticket helper<br/>hermes gateway tickets --serve"]
        GATE["Hermes gateway<br/>127.0.0.1, a port of its own choice"]
        DESK -- "A1: asks for a ticket" --> HELP
        DESK -- "A2: request + ticket" --> GATE
    end
    subgraph MS["Model server: on the PC or elsewhere at home"]
        API["OpenAI-style API<br/>/v1/chat/completions, /v1/models"]
        STATE["Its own state pages<br/>differ by server"]
    end
    GATE -- "B: the chat, with Hermes's<br/>instructions and tools" --> API
    DESK -- "C1: Model only chats,<br/>wake-up, suggestions" --> API
    DESK -- "C2: is the model loaded,<br/>is it busy" --> STATE
```

| | From | To | Used for | Who configures it |
|---|---|---|---|---|
| **A** | Desktop | Hermes's gateway on the same PC | Every Hermes chat, files, speech, the model list | Nobody: Desktop finds Hermes itself |
| **B** | Hermes | The model server | The model's part of a Hermes chat | You, in Hermes: `hermes model` or its settings file |
| **C** | Desktop | The model server | "Model only" chats, the early wake-up, the model's state, suggested messages | Nobody: Desktop reads the address from Hermes's settings |

So there is one place to configure, Hermes. Desktop follows it.

---

## A. Desktop to Hermes

### Finding Hermes and getting its address

Hermes's gateway listens on the PC itself only, on a port it chooses when it starts, and accepts a request only with a single-use ticket. Hermes ships a helper for programs like Desktop: `hermes gateway tickets --serve`. Desktop keeps one copy of the helper running and talks to it over its standard input and output.

```mermaid
sequenceDiagram
    participant D as Caduceus Link Desktop
    participant T as Ticket helper
    participant G as Hermes gateway

    Note over D: looks for the hermes command: PATH,<br/>LocalAppData/hermes/bin, .hermes/bin, .local/bin,<br/>or "hermes_command" in agent.json
    D->>T: starts "hermes gateway tickets --serve"
    alt the gateway runs
        T-->>D: its address, 127.0.0.1 and the port
    else the gateway does not run
        T-->>D: not running
        D->>G: runs "hermes gateway ensure", which starts it without a window
        Note over D: the phone is told: "being started,<br/>try again in half a minute"
    end
    loop every request of a phone
        D->>T: a ticket, for this purpose and this profile
        T-->>D: one ticket, valid once
        D->>G: the request with the ticket
    end
```

- You do not start Hermes's window for the phone, and you set nothing in Hermes for Caduceus Link.
- If the gateway moves to another port, for example after an update of Hermes, the next failed request makes Desktop ask the helper again.
- If Hermes is installed in an unusual place, write its full path as `"hermes_command"` into `agent.json` in Desktop's settings folder.

### Tickets and profiles

| Kind of request | Ticket | Carried as |
|---|---|---|
| The chat connection, a WebSocket to `/api/ws` | Purpose `interactive`. Serves every profile | Inside the WebSocket's protocol list |
| A plain request: a file, the settings, an upload | Purpose `native-http`, made out for one profile | The header `X-Hermes-Gateway-Ticket` |

A plain request for the profile `clean` carries `profile=clean` in its address, and Desktop asks the helper for a ticket of that profile. A ticket of the main profile is refused for a file of a clean chat. When the helper says the profile does not exist, that is how the [Setup check](DESKTOP.md#7-check) learns that `clean` is missing.

Desktop removes anything the phone sent in the place of a credential (`Authorization`, `Cookie`, Hermes's own token headers) and adds the ticket itself. No Hermes credential ever reaches the phone.

### One message of a Hermes chat

```mermaid
sequenceDiagram
    actor U as You
    participant A as App
    participant D as Desktop
    participant G as Hermes gateway
    participant M as Model server

    U->>A: types a message
    A->>D: session.create (first message of a chat):<br/>model and provider picked in the app, profile
    D->>G: the same, over the WebSocket
    G-->>A: the session's id and its model
    A->>D: prompt.submit: the text, pictures and files
    D->>G: the same
    G->>M: POST /v1/chat/completions, with Hermes's<br/>instructions, memory and tool list
    M-->>G: the answer, streamed
    G-->>A: events: thoughts, text as it is written
    opt the model asks for a tool
        G-->>A: tool.start: which tool, with what input
        Note over G: Hermes runs the tool on the PC
        G-->>A: tool.complete: the result
        G->>M: the result, for the model to go on
    end
    G-->>A: the answer is complete
    opt the answer names a file
        A->>D: GET /api/fs/download, with the chat's id and profile
        D->>G: the same, with a ticket of that profile
        G-->>A: the file
    end
```

The app speaks to Hermes in Hermes's own terms; Desktop passes the frames through unchanged and only adds the ticket. That is why a chat begun on the phone shows up in Hermes's window and the other way round.

---

## B. Hermes to the model server

Hermes sends the chat to the address in its settings. For a server of your own that is an OpenAI-style address ending in `/v1`. Hermes keeps such servers in two places, and Desktop reads both:

| Place in Hermes's `config.yaml` | Written by | Fields |
|---|---|---|
| `model:` | `hermes model` | `default` (the model's name), `provider`, `base_url`, `context_length` |
| `custom_providers:`, a list | `hermes model`, "Custom endpoint", and editing by hand | `name`, `base_url`, `model`, optional `models`, `api_key`, `api_mode` |
| `providers:`, keyed by a name | The settings of Hermes's window, "Custom Endpoints" | `name`, the address as `base_url`, `url` or `api`, the model as `model` or `default_model`, optional `models` |

What this decides in the app:

- **The model list.** The app shows the models Hermes offers: those of your own servers and those of the cloud providers set up in Hermes.
- **The mark "local" or "cloud".** A model is local when its server's address is the PC itself (`127.0.0.1`, `localhost`) or a computer of the home network: a private address (`192.168.x.x`, `10.x.x.x`, `172.16` to `172.31`, `169.254.x.x`) or a name that ends in `.local`. Everything else is cloud, and the app asks before it sends a first message there.
- **A built-in provider with your own address.** If you chose one of Hermes's built-in providers, such as "LM Studio", and gave it your server's address, Hermes tells the app no address for it. From version 0.1.17 Desktop reads the address from the profile's settings file (`model.base_url`), or for "LM Studio" from `LM_BASE_URL` in the profile's `.env` file, and tells the app that Hermes's own model runs at home.

Each profile has its own settings file. The profile `clean` needs a model too: `hermes -p clean model`.

---

## C. Desktop to the model server, past Hermes

These requests go straight from Desktop to the model server. Hermes never sees them, and none of them ever goes to a cloud model.

| What | The request Desktop sends | When |
|---|---|---|
| "Model only" chat | `POST /v1/chat/completions`, streamed: the conversation, the model's name, and from the phone only `max_tokens`, `temperature` and the thinking level | Each message of such a chat |
| Wake-up | `POST /v1/chat/completions` with the one word "Hi" and `max_tokens: 1` | When the app opens, so the model is in memory before you finish typing |
| Is the server running | `GET /v1/models` | Before a server is chosen, and in the Setup check |
| The model's state | Pages that differ by server, see below | While the model dialog is open in the app |
| Suggested next messages | `POST /v1/chat/completions` with your last message and the answer | After an answer, if you switched this on |

Desktop sends no key on this path. A server that demands a key answers Hermes, which has the key, but not these requests.

### Which server and model are taken

```mermaid
flowchart TD
    START["A Model only chat,<br/>or a wake-up for one"] --> PICK{"Is a model picked<br/>in the app?"}
    PICK -- "yes" --> LISTED{"Is it listed in Hermes on a<br/>server on the PC or at home?"}
    LISTED -- "yes" --> USEPICK["That model on that server.<br/>No other answers in its place"]
    LISTED -- "no" --> DEF
    PICK -- "no" --> DEF{"Does Hermes's own model<br/>run on the PC or at home?"}
    DEF -- "yes" --> USEDEF["Hermes's own model"]
    DEF -- "no, it is a cloud model" --> ANY{"Does Hermes list a server<br/>on the PC or at home?"}
    ANY -- "no" --> NONE["Refused: no model to talk to directly"]
    ANY -- "yes" --> ASK["Each server is asked once whether it runs:<br/>those on the PC first, then those at home"]
    ASK -- "one answers" --> FIRST["Its usual model"]
    ASK -- "none answers" --> DOWN["Refused: no model server answers"]
```

### The model's state

The model dialog in the app shows whether the model is in memory and whether it is busy. Every server lists its models at `/v1/models`. Beyond that each kind is asked in its own way, and what a server does not tell is shown as unknown.

| Server | Recognised by | Loaded or asleep | Busy |
|---|---|---|---|
| Strata | `/api/serving` answers with its counters | The model's phase at `/api/native`: unloaded, loading, or in memory | Requests being answered and requests waiting |
| Ollama | `/api/ps` answers | Whether the model is in the list of models held in memory | Not told |
| llama.cpp | `/slots` answers | In memory for as long as the server runs | How many of its slots are writing |
| Any other | | Only what `/v1/models` says | Not told |

```mermaid
stateDiagram-v2
    [*] --> Off: nothing answers at the address
    Off --> Asleep: the server is started
    Asleep --> Loading: the app opens and Desktop sends the wake-up, or a message arrives
    Loading --> Loaded: the model is in memory
    Loaded --> Asleep: the server puts an idle model away to free memory
    Loaded --> Off: the server is stopped
```

While the model loads, the app shows "The model is loading on the PC" with a count of seconds, and in a spoken conversation it says so aloud. The graphics cards' memory, read with `nvidia-smi` on the PC that runs Desktop, is shown in the same dialog.

---

## Setting up a model server

Any server that speaks the OpenAI chat API at an address ending in `/v1` works: Hermes needs `POST /v1/chat/completions`, and Desktop also uses `GET /v1/models`. The steps are the same for all of them:

1. Start the server and note its address, port and the model's name. `GET http://ADDRESS:PORT/v1/models` lists the names.
2. Tell Hermes: `hermes model`, then "Custom endpoint", or the entry below in `config.yaml`.
3. Give the profile `clean` the same server: `hermes -p clean model`.
4. Open **Setup check** in Desktop. The lines "Model servers at home" and "Model only chats" must be green.

The entry, for every server. Put it first in the list if you want it to be the one that "Model only" chats fall back to:

```yaml
custom_providers:
  - name: My server
    base_url: http://ADDRESS:PORT/v1
    model: MODEL-NAME
    api_key: no-key-required
    api_mode: chat_completions
```

To make it Hermes's own model as well:

```sh
hermes config set model.default MODEL-NAME
hermes config set model.provider custom:my-server
hermes config set model.base_url http://ADDRESS:PORT/v1
hermes config set model.context_length CONTEXT
```

`ADDRESS` is `127.0.0.1` for a server on the same PC as Hermes, or the server's address in your home network. `CONTEXT` is the context size the server was started with; Hermes plans the length of a chat by it.

| Server | Usual address on its own PC | The model's name | What to know |
|---|---|---|---|
| **Strata** | `http://127.0.0.1:PORT/v1`, with the port you gave the host when you started it | As Strata lists it at `/v1/models` | Tells the most about its state. Answers one request at a time; others wait, and the app shows how many |
| **llama.cpp** (`llama-server`) | `http://127.0.0.1:8080/v1` | Any name works with one model loaded; take the one from `/v1/models` | Start it with `--host` set to the PC's network address to serve other computers. Holds its model for as long as it runs |
| **Ollama** | `http://127.0.0.1:11434/v1` | The tag, for example `qwen3:latest` | Loads a model at the first request and puts it away after a few idle minutes. Its context size is its own setting, not the one in Hermes |
| **LM Studio** | `http://127.0.0.1:1234/v1` | As shown in its server tab | Switch its local server on. If you pick Hermes's built-in provider "LM Studio", version 0.1.17 is needed for the "local" mark |
| **Another server** | Its own | From `/v1/models` | Works for chats when it speaks the OpenAI chat API. Its state shows as unknown beyond what `/v1/models` says |

### With Strata, step by step

Strata was the server this project was developed with.

1. **Start the Strata host** with a fixed port, and with the model you want as its default. To serve other computers at home as well, bind it to the PC's network address and not to `127.0.0.1` only.
2. **Read the model's name**: `GET http://ADDRESS:PORT/v1/models`.
3. **Add the entry above to Hermes**, with that address, port and name, and set `model.context_length` to the context size Strata was started with.
4. **Do the same for the profile `clean`.**
5. **Check** in Desktop's Setup check: the server's line says "answers".

What you will see in daily use:

- **After an idle time Strata puts the model away** to free the memory of the graphics card. The app's model dialog then shows it asleep. Opening the app sends the wake-up, and the app counts the seconds while Strata reads the model back in. The first answer after a long pause therefore takes longer; that is the load, not the link.
- **One request at a time.** A second chat, or a suggestion, waits for the first. The model dialog shows how many requests are being answered and how many wait.
- **A larger context costs memory and time.** Set the same number in Strata and in Hermes. If Hermes counts on more context than the server has, a long chat can fail; if it counts on less, room is left unused.
- **Strata on another computer at home** works for all kinds of chat from version 0.1.14. Desktop does not have to run on that computer; only Hermes and Desktop must share one PC.

### When the model server is on another computer

```mermaid
flowchart LR
    subgraph WPC["The PC with Hermes"]
        D2["Caduceus Link Desktop"]
        H2["Hermes Agent"]
    end
    subgraph SRV["Model server at home"]
        S2["192.168.x.x:PORT/v1"]
    end
    D2 -- "this PC only" --> H2
    H2 -- "Hermes chats" --> S2
    D2 -- "Model only chats, wake-up, state" --> S2
```

- The server must listen on its network address, and its firewall must let the PC in on that port.
- The address in Hermes is the server's private address or a `.local` name. A public address or an ordinary domain name counts as cloud.
- The graphics-card memory in the model dialog is that of the PC with Desktop, not of the server.
- The link between the two computers is plain HTTP inside your home network. Do not use this over the internet without a tunnel of your own.

## When something does not fit

| What you see | Which connection | Look at |
|---|---|---|
| "Hermes Agent was not found on this PC" | A | The `hermes` command, or `"hermes_command"` in `agent.json` |
| "Hermes was not running on the PC and is being started" | A | Wait half a minute. If it repeats: `hermes gateway ensure` in a terminal |
| Clean and temporary chats cannot start | A, the profile | `hermes profile create clean`, then `hermes -p clean model` |
| A Hermes chat answers "connection refused" or times out, "Model only" too | B and C | The model server is not running, or its address in Hermes is wrong |
| Hermes chats work, "Model only" chats are refused | C | The server is not in `custom_providers` or `providers` with a model, its address is not on the PC or at home, or it demands a key |
| Your own model is marked "cloud" | B | The address is public or a domain name; or it is a built-in provider and Desktop is older than 0.1.17 |
| The first answer takes half a minute | B | The server had put the model away. Normal |

The **Setup check** in Desktop and in the app tests A, B's address and C in one go and names the line that fails.
