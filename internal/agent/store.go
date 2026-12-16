// Package agent is the program that runs next to Hermes on the home PC.
package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const configFile = "agent.json"

// Config is the agent's settings file. It contains the PC's private key and must stay private to the user.
type Config struct {
	Private string `json:"private"`
	Public  string `json:"public"`
	Name    string `json:"name"`

	Relay RelayRef `json:"relay"`

	// Services are the only destinations a phone can reach, by name. A target is either a fixed
	// "host:port", or "@hermes" for the Hermes gateway on this PC, which the agent finds and logs in to itself.
	Services map[string]string `json:"services"`

	// HermesCommand is the path of the hermes program. Empty means look it up.
	HermesCommand string `json:"hermes_command,omitempty"`

	// Voice says whether the agent speaks the answers itself, with a voice made on this PC.
	Voice VoiceRef `json:"voice,omitzero"`

	Phones  []Phone  `json:"phones"`
	Pairing *Pairing `json:"pairing,omitempty"`
}

// RelayRef says where the relay is and which key it must prove.
type RelayRef struct {
	Embedded string `json:"embedded,omitempty"` // local relay identity directory, relative to Desktop
	Addr     string `json:"addr"`
	Key      string `json:"key"`
	Enroll   string `json:"enroll,omitempty"` // removed after the first successful registration
}

// Phone is one paired device.
type Phone struct {
	ID    string    `json:"id"`
	Key   string    `json:"key"`
	Name  string    `json:"name,omitempty"`
	Added time.Time `json:"added"`
}

// Pairing is an open pairing window.
type Pairing struct {
	Secret  string    `json:"secret"`
	Expires time.Time `json:"expires"`
}

// Open reports whether the window can still be used.
func (p *Pairing) Open() bool { return p != nil && p.Secret != "" && time.Now().Before(p.Expires) }

// Store reads and updates the settings file. The running agent and the command line tools
// both use it, so every change goes through a lock file and an atomic rename.
type Store struct{ path string }

// DefaultDir is the per-user settings folder, for example %AppData%\caduceus on Windows.
func DefaultDir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		return "."
	}
	return filepath.Join(d, "caduceus")
}

func NewStore(dir string) *Store { return &Store{path: filepath.Join(dir, configFile)} }

func (s *Store) Path() string { return s.path }

// Exists reports whether the agent has been set up.
func (s *Store) Exists() bool {
	_, err := os.Stat(s.path)
	return err == nil
}

// ModTime is used by the running agent to notice changes made by the command line tools.
func (s *Store) ModTime() time.Time {
	fi, err := os.Stat(s.path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func (s *Store) Load() (Config, error) {
	var c Config
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, errors.New("the agent is not set up yet: run \"caduceus agent init\" first")
		}
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, errors.New("settings file is damaged: " + err.Error())
	}
	if c.Services == nil {
		c.Services = map[string]string{}
	}
	return c, nil
}

func (s *Store) write(c Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Create writes a new settings file and refuses to overwrite an existing one.
func (s *Store) Create(c Config) error {
	if s.Exists() {
		return errors.New("already set up: " + s.path)
	}
	return s.write(c)
}

func (s *Store) lock() (func(), error) {
	lp := s.path + ".lock"
	deadline := time.Now().Add(5 * time.Second)
	for {
		f, err := os.OpenFile(lp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(lp) }, nil
		}
		if fi, serr := os.Stat(lp); serr == nil && time.Since(fi.ModTime()) > 30*time.Second {
			os.Remove(lp) // left behind by a crashed process
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("settings file is locked by another caduceus process")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Update loads the settings, applies fn and saves the result, all under the lock.
// If fn returns an error nothing is written.
func (s *Store) Update(fn func(*Config) error) (Config, error) {
	unlock, err := s.lock()
	if err != nil {
		return Config{}, err
	}
	defer unlock()
	c, err := s.Load()
	if err != nil {
		return c, err
	}
	if err := fn(&c); err != nil {
		return c, err
	}
	return c, s.write(c)
}
