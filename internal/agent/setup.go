package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// A check of the whole setup, and where the model of a Hermes profile runs.
//
// Both are answered by the agent itself and never passed on to Hermes as a request of the phone.
// The check looks at what is there: whether Hermes answers, which model servers it knows and
// whether they run, whether the second profile exists. Nothing is sent to a model, so the check
// loads none and disturbs no answer. Each line says what is wrong and how to put it right.

// SetupPath is the request for the check of the setup.
const SetupPath = "/caduceus/setup"

// ModelDefaultPath is the request for the model a profile of Hermes uses, and where it runs.
const ModelDefaultPath = "/caduceus/model/default"

// cleanProfile is the Hermes profile the app keeps its clean and temporary chats in.
const cleanProfile = "clean"

// SetupCheck is one line of the check. State is "ok", "warn" (it works, with a limit) or "fail".
type SetupCheck struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"` // what to do, with the commands to type
}

// modelDefault is what a phone is told about the model of a profile.
type modelDefault struct {
	Model          string `json:"model,omitempty"`
	Local          bool   `json:"local"`                     // it runs on this PC or in the network at home
	ProfileMissing bool   `json:"profile_missing,omitempty"` // Hermes has no profile of that name
}

// errNoProfile is returned when Hermes has no profile of the name asked for.
var errNoProfile = errors.New("Hermes has no profile of that name")

// profileConfig reads the settings of one profile of Hermes. profile "" is the main one.
func (p *hermesProxy) profileConfig(ctx context.Context, profile string) ([]byte, error) {
	ticket, origin, err := p.t.ticket("native-http", profile)
	var refused *errProfile
	if errors.As(err, &refused) {
		return nil, errNoProfile
	}
	if err != nil {
		return nil, errors.New("Hermes is not reachable on the PC")
	}
	address := origin.String() + "/api/config"
	if profile != "" {
		address += "?profile=" + profile
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	req.Header.Set(ticketHeader, ticket)
	resp, err := p.client.RoundTrip(req)
	if err != nil {
		p.t.reset()
		return nil, errors.New("Hermes did not answer on the PC")
	}
	config, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		return nil, errNoProfile
	}
	// Hermes's API does not tell the address of a built-in provider: it is read from Hermes's files.
	return withModelBase(config, hermesHome(profile)), nil
}

func (p *hermesProxy) handleModelDefault(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var ask struct {
		Profile string `json:"profile"`
	}
	if b, err := io.ReadAll(io.LimitReader(r.Body, 4096)); err == nil {
		json.Unmarshal(b, &ask)
	}
	profile := ""
	if ask.Profile == cleanProfile {
		profile = cleanProfile
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	var answer modelDefault
	config, err := p.profileConfig(ctx, profile)
	switch {
	case err == errNoProfile:
		answer.ProfileMissing = true
	case err == nil:
		_, answer.Model, answer.Local = modelEndpoint(config)
	}
	json.NewEncoder(w).Encode(answer)
}

func (p *hermesProxy) handleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"checks": p.setupChecks(ctx)})
}

// SetupChecks looks at the setup of this PC, for the window of the PC program.
func (a *Agent) SetupChecks(ctx context.Context) []SetupCheck {
	if _, ok := a.snapshot().Services["hermes"]; !ok {
		return []SetupCheck{{ID: "hermes", Title: "Hermes", State: "fail", Detail: "This PC does not offer Hermes to phones."}}
	}
	return a.hermesProxyFor().setupChecks(ctx)
}

const (
	fixModelServer = "Add your model server in Hermes: run \"hermes model\" on the PC and choose \"Custom endpoint\", or add it in the settings of Hermes's window. Give the server's address and a model."
	fixClean       = "On the PC run:\nhermes profile create clean\nhermes -p clean model"
)

func (p *hermesProxy) setupChecks(ctx context.Context) []SetupCheck {
	var out []SetupCheck
	add := func(id, title, state, detail, fix string) {
		out = append(out, SetupCheck{ID: id, Title: title, State: state, Detail: detail, Fix: fix})
	}

	config, err := p.profileConfig(ctx, "")
	if err != nil {
		reason := err.Error()
		if _, _, terr := p.t.ticket("native-http", ""); terr != nil {
			reason = terr.Error()
		}
		add("hermes", "Hermes", "fail", "Hermes does not answer on this PC: "+reason,
			"Install Hermes Agent, or start it once. This prints 391 when Hermes works:\nhermes -z \"What is 17 times 23? Answer with the number only.\"")
		return append(out, p.voiceCheck())
	}
	_, model, local := modelEndpoint(config)
	switch {
	case model == "":
		add("hermes", "Hermes", "warn", "Hermes runs on this PC, but no model is set in it.", "On the PC run:\nhermes model")
	case local:
		add("hermes", "Hermes", "ok", "Runs on this PC. Its model is "+model+", on this PC or in the network at home.", "")
	default:
		add("hermes", "Hermes", "ok", "Runs on this PC. Its model is "+model+", a cloud model: the app asks before it uses one.", "")
	}

	// The model servers of the user's own, each asked once whether it runs.
	type server struct {
		base, model string
		up          bool
	}
	var servers []server
	seen := map[string]bool{}
	for _, s := range localServers(config) {
		if !seen[s.base] {
			seen[s.base] = true
			servers = append(servers, server{base: s.base, model: s.model})
		}
	}
	up := 0
	var lines []string
	for i := range servers {
		servers[i].up = serverAnswers(ctx, p.client, servers[i].base)
		word := "does not answer"
		if servers[i].up {
			word = "answers"
			up++
		}
		lines = append(lines, servers[i].base+" "+word)
	}
	switch {
	case len(servers) == 0:
		add("servers", "Model servers at home", "warn",
			"Hermes lists no model server on this PC or in the network at home. Chats can run on a cloud model only.", fixModelServer)
	case up == 0:
		add("servers", "Model servers at home", "fail", strings.Join(lines, "\n"), "Start the model server, and check its address in the settings of Hermes.")
	default: // one that does not run is no fault: a second server is often started only when it is wanted
		add("servers", "Model servers at home", "ok", strings.Join(lines, "\n"), "")
	}

	// Chats with the model alone.
	if base, m, _, derr := directModel(ctx, p.client, config, ""); derr != nil {
		fix := fixModelServer
		if derr == errNoLocalAnswer {
			fix = "Start the model server."
		}
		add("direct", "\"Model only\" chats", "fail", "Not possible now: "+derr.Error()+".", fix)
	} else {
		add("direct", "\"Model only\" chats", "ok", "They use "+m+" at "+base+", unless another model is picked in the app.", "")
	}

	// The second profile, for clean and temporary chats.
	clean, cerr := p.profileConfig(ctx, cleanProfile)
	switch {
	case cerr == errNoProfile:
		add("clean", "Clean and temporary chats", "fail",
			"Hermes has no profile named \"clean\", so these two kinds of chat get no answer. The other kinds work.", fixClean)
	case cerr != nil:
		add("clean", "Clean and temporary chats", "warn", "The profile \"clean\" could not be read: "+cerr.Error()+".", "")
	default:
		_, cm, cl := modelEndpoint(clean)
		switch {
		case cm == "":
			add("clean", "Clean and temporary chats", "fail", "The profile \"clean\" has no model.", "On the PC run:\nhermes -p clean model")
		case cl:
			add("clean", "Clean and temporary chats", "ok", "The profile \"clean\" uses "+cm+", on this PC or in the network at home.", "")
		default:
			add("clean", "Clean and temporary chats", "warn",
				"The profile \"clean\" uses "+cm+", a cloud model, so a temporary chat leaves the PC.",
				"To keep them at home, choose your own model server for it:\nhermes -p clean model")
		}
	}

	// What is said into the phone is turned into text by Hermes.
	var speech struct {
		STT struct {
			Enabled  *bool  `json:"enabled"`
			Provider string `json:"provider"`
		} `json:"stt"`
	}
	json.Unmarshal(config, &speech)
	provider := strings.TrimSpace(speech.STT.Provider)
	switch {
	case speech.STT.Enabled != nil && !*speech.STT.Enabled:
		add("speech", "Speech to text", "warn", "Switched off in Hermes, so the microphone in the app gives no text.",
			"In Hermes's config.yaml set:\nstt:\n  enabled: true\n  provider: local")
	case provider == "" || strings.HasPrefix(provider, "local"):
		add("speech", "Speech to text", "ok", "Done on this PC.", "")
	default:
		add("speech", "Speech to text", "warn", "Your speech goes to the service \""+provider+"\" to be turned into text.",
			"To keep it on the PC, in Hermes's config.yaml set:\nstt:\n  provider: local")
	}
	return append(out, p.voiceCheck())
}

// voiceCheck tells whether this PC makes the voice for the phones.
func (p *hermesProxy) voiceCheck() SetupCheck {
	c := SetupCheck{ID: "voice", Title: "Voice made on the PC", State: "warn"}
	if p.voice == nil {
		c.Detail = "Not available in this program. Phones read answers with their own voice."
		return c
	}
	python, names := VoicesInstalled(p.voice.dir)
	switch {
	case python == "" || len(names) == 0:
		c.Detail = "No voice is installed on this PC. Phones read answers with their own voice."
		c.Fix = "Optional. Install Piper and a voice as the README says under \"The voice made on the PC\", then switch it on in the preferences of Caduceus Link Desktop."
	case !p.voice.cfg().On:
		c.Detail = strconv.Itoa(len(names)) + " voices are installed, but \"Make the voice on this PC\" is switched off."
		c.Fix = "Switch it on in the preferences of Caduceus Link Desktop."
	default:
		c.State = "ok"
		c.Detail = "On, for " + strings.Join(VoiceLanguages(names), ", ") + "."
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			c.State = "warn"
			c.Detail += " ffmpeg was not found, so the sound travels as WAV, which is much larger."
			c.Fix = "Install ffmpeg and put it on the PATH, then start Caduceus Link Desktop again."
		}
	}
	return c
}
