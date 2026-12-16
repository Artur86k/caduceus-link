package agent

import (
	"errors"
	"strings"
	"time"
)

// Status is what a control panel shows about a running agent.
type Status struct {
	ID             string         `json:"id"`
	RelayAddr      string         `json:"relay_addr"`
	RelayConnected bool           `json:"relay_connected"`
	RelaySince     time.Time      `json:"relay_since"`           // when the current connection was made
	RelayError     string         `json:"relay_error,omitempty"` // why the last attempt failed
	Online         map[string]int `json:"online"`                // phone ID -> open connections
}

// Status reports the state of the link right now.
func (a *Agent) Status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Status{ID: a.ID(), RelayAddr: a.cfg.Relay.Addr, RelayConnected: a.ctrl != nil, RelaySince: a.since, RelayError: a.lastErr,
		Online: make(map[string]int, len(a.live))}
	for id, set := range a.live {
		s.Online[id] = len(set)
	}
	return s
}

// HermesCheck asks the Hermes ticket helper whether the gateway is up and returns its local address.
// It is the same step a phone request goes through, without sending anything to Hermes itself.
func (a *Agent) HermesCheck() (string, error) {
	if _, ok := a.snapshot().Services["hermes"]; !ok {
		return "", errors.New("this PC does not offer Hermes to phones")
	}
	_, origin, err := a.hermesProxyFor().t.ticket("native-http", "")
	if err != nil {
		return "", err
	}
	return origin.Host, nil
}

// RenamePhone changes the name a paired device is listed under.
func RenamePhone(store *Store, id, name string) error {
	name = strings.TrimSpace(name)
	if len(name) > 64 {
		name = name[:64]
	}
	_, err := store.Update(func(c *Config) error {
		for i := range c.Phones {
			if c.Phones[i].ID == id {
				c.Phones[i].Name = name
				return nil
			}
		}
		return errors.New("no paired device with that ID")
	})
	return err
}

// SetName changes the name phones see for this PC. Phones that are already paired keep the old one.
func SetName(store *Store, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("the name cannot be empty")
	}
	if len(name) > 64 {
		name = name[:64]
	}
	_, err := store.Update(func(c *Config) error { c.Name = name; return nil })
	return err
}

// SetVoice switches the voice made on this PC on or off and chooses the voice for a language.
// A nil on and an empty language leave that part as it is.
func SetVoice(store *Store, on *bool, lang, name string) error {
	_, err := store.Update(func(c *Config) error {
		if on != nil {
			c.Voice.On = *on
		}
		if lang != "" && omniName.MatchString(name) {
			if c.Voice.OmniVoices == nil {
				c.Voice.OmniVoices = map[string]string{}
			}
			c.Voice.OmniVoices[lang] = name
		} else if lang != "" {
			if c.Voice.Voices == nil {
				c.Voice.Voices = map[string]string{}
			}
			c.Voice.Voices[lang] = name
		}
		return nil
	})
	return err
}

// VoiceWarm has the local voice read its voices from disk now, ahead of the next answer.
func (a *Agent) VoiceWarm() { go a.hermesProxyFor().voice.warm() }

// StopPairing closes an open pairing window, so a code that was shown can no longer be used.
func StopPairing(store *Store) error {
	_, err := store.Update(func(c *Config) error { c.Pairing = nil; return nil })
	return err
}
