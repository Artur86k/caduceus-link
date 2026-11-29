package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

// SpeechVoice reports how Hermes speaks: the name of its speech service, and of the voice it uses there.
func (c *Core) SpeechVoice() (provider, voice string, err error) {
	provider, voice, _, _, err = c.speechSettings()
	return provider, voice, err
}

// SpeechLanguage reports which language Hermes expects to hear: a code such as "de", or "" when
// it works the language out from each recording.
func (c *Core) SpeechLanguage() (string, error) {
	_, _, language, _, err := c.speechSettings()
	return language, err
}

// speechSettings reads the few settings of Hermes that concern speaking and listening. own is the
// language written into the settings of the listening service itself, which goes before the general one.
func (c *Core) speechSettings() (provider, voice, language, own string, err error) {
	b, err := c.Get("/api/config")
	if err != nil {
		return "", "", "", "", err
	}
	var cfg struct {
		TTS map[string]json.RawMessage `json:"tts"`
		STT map[string]json.RawMessage `json:"stt"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return "", "", "", "", errors.New("the settings of Hermes could not be read")
	}
	json.Unmarshal(cfg.TTS["provider"], &provider)
	var block struct {
		Voice string `json:"voice"`
	}
	json.Unmarshal(cfg.TTS[provider], &block)
	var listener string
	json.Unmarshal(cfg.STT["provider"], &listener)
	var mine struct {
		Language string `json:"language"`
	}
	json.Unmarshal(cfg.STT[listener], &mine)
	json.Unmarshal(cfg.STT["language"], &language)
	if mine.Language != "" {
		language = mine.Language
	}
	return provider, block.Voice, language, mine.Language, nil
}

var languageCode = regexp.MustCompile(`^[a-z]{2,3}$`)

// SetSpeechLanguage tells Hermes which language it will hear, or with "" lets it find out by
// itself. Hermes decides this for every recording alike, so it is a setting of Hermes on the PC.
// Knowing the language matters most for short phrases, which are otherwise often taken for English.
func (c *Core) SetSpeechLanguage(language string) error {
	if language != "" && !languageCode.MatchString(language) {
		return errors.New("that does not look like a language code")
	}
	_, _, _, own, err := c.speechSettings()
	if err != nil {
		return err
	}
	stt := map[string]any{"language": language}
	if own != "" {
		// The listening service has a language of its own written down, and that one wins. Change it too.
		var cfg struct {
			STT struct {
				Provider string `json:"provider"`
			} `json:"stt"`
		}
		if b, err := c.Get("/api/config"); err == nil && json.Unmarshal(b, &cfg) == nil && cfg.STT.Provider != "" {
			stt[cfg.STT.Provider] = map[string]any{"language": language}
		}
	}
	body, _ := json.Marshal(map[string]any{"config": map[string]any{"stt": stt}})
	resp, err := c.do(http.MethodPut, "/api/config", body, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return nil
}

// forgetVoice makes the next answer ask Hermes anew which voice it speaks with.
func (c *Core) forgetVoice() {
	c.mu.Lock()
	c.voiceKnownAt = time.Time{}
	c.mu.Unlock()
}

var voiceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{2,79}$`)

// SetSpeechVoice changes the voice Hermes speaks with. It is a setting of Hermes on the PC, so the
// change also holds for the Hermes window there. Only this one setting is sent; Hermes leaves the
// rest of its settings as they are.
func (c *Core) SetSpeechVoice(voice string) error {
	if !voiceName.MatchString(voice) {
		return errors.New("that does not look like a voice name")
	}
	provider, _, err := c.SpeechVoice()
	if err != nil {
		return err
	}
	if provider != "edge" {
		return fmt.Errorf("Hermes speaks through %q, and that voice is chosen in Hermes on the PC", provider)
	}
	body, _ := json.Marshal(map[string]any{"config": map[string]any{"tts": map[string]any{"edge": map[string]any{"voice": voice}}}})
	resp, err := c.do(http.MethodPut, "/api/config", body, "application/json")
	if err != nil {
		return err
	}
	c.forgetVoice()
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return nil
}
