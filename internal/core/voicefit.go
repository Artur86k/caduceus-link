package core

import (
	"strings"
	"time"
	"unicode"
)

// Which voice can read which text.
//
// A voice of the speech service reads the scripts of its own language and nothing else. Given
// Russian text, an English voice returns no sound at all; so does a Chinese voice. (Measured: every
// Latin-script voice reads English, German, Spanish and French, with an accent; none of them reads
// Cyrillic or Chinese; the multilingual voices read everything.) The person using the app is free
// to pick any voice and any language, and may well pick two that do not go together. That must not
// leave them with a silent phone: text the chosen voice cannot read goes straight to the phone's
// own voice, without first asking the service and waiting for its refusal, sentence after sentence.

// script names the writing system most of the letters of a text belong to.
func script(text string) string {
	counts := map[string]int{}
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		switch {
		case unicode.Is(unicode.Latin, r):
			counts["latin"]++
		case unicode.Is(unicode.Cyrillic, r):
			counts["cyrillic"]++
		case unicode.Is(unicode.Han, r):
			counts["han"] += 2 // one character says as much as several letters
		case unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r):
			counts["kana"] += 2
		case unicode.Is(unicode.Hangul, r):
			counts["hangul"] += 2
		case unicode.Is(unicode.Arabic, r):
			counts["arabic"]++
		case unicode.Is(unicode.Hebrew, r):
			counts["hebrew"]++
		case unicode.Is(unicode.Greek, r):
			counts["greek"]++
		case unicode.Is(unicode.Devanagari, r):
			counts["devanagari"]++
		case unicode.Is(unicode.Thai, r):
			counts["thai"]++
		default:
			counts["other"]++
		}
	}
	best, most := "", 0
	for name, n := range counts {
		if n > most || (n == most && name < best) {
			best, most = name, n
		}
	}
	return best
}

// The scripts a voice reads besides Latin, by the language its name begins with.
var voiceScripts = map[string][]string{
	"ru": {"cyrillic"}, "uk": {"cyrillic"}, "be": {"cyrillic"}, "bg": {"cyrillic"}, "kk": {"cyrillic"},
	"mk": {"cyrillic"}, "sr": {"cyrillic"}, "mn": {"cyrillic"},
	"zh": {"han"}, "yue": {"han"}, "wuu": {"han"},
	"ja": {"han", "kana"}, "ko": {"hangul"},
	"ar": {"arabic"}, "fa": {"arabic"}, "ur": {"arabic"}, "ps": {"arabic"},
	"he": {"hebrew"}, "el": {"greek"}, "hi": {"devanagari"}, "mr": {"devanagari"}, "ne": {"devanagari"}, "th": {"thai"},
}

// voiceReads reports whether the voice can be expected to read the text. An unknown voice, or text
// in a script not listed here, gets the benefit of the doubt: the service is asked, and if it
// refuses, the phone speaks after all.
func voiceReads(voice, text string) bool {
	if voice == "" || strings.Contains(voice, "Multilingual") {
		return true
	}
	s := script(text)
	if s == "" || s == "latin" || s == "other" {
		return true
	}
	lang := strings.ToLower(voice)
	if i := strings.IndexByte(lang, '-'); i > 0 {
		lang = lang[:i]
	}
	for _, can := range voiceScripts[lang] {
		if can == s {
			return true
		}
	}
	return false
}

// SetPhoneVoices tells which languages the phone's own voice speaks, as codes such as "ru".
func (c *Core) SetPhoneVoices(languages []string) {
	m := map[string]bool{}
	for _, l := range languages {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			m[l] = true
		}
	}
	c.mu.Lock()
	c.phoneVoices = m
	c.mu.Unlock()
}

// phoneCanSay reports whether the phone's own voice can be expected to say the text. While the
// phone has not said what it speaks, it is taken to speak everything.
func (c *Core) phoneCanSay(text string) bool {
	c.mu.Lock()
	can := c.phoneVoices
	c.mu.Unlock()
	if can == nil {
		return true
	}
	switch script(text) {
	case "cyrillic":
		if strings.ContainsAny(text, "іїєґІЇЄҐ") {
			return can["uk"]
		}
		return can["ru"] || can["uk"]
	case "han":
		return can["zh"]
	case "kana":
		return can["ja"]
	case "hangul":
		return can["ko"]
	case "latin", "":
		return len(can) > 0 // which Latin-script language it is cannot be told from the letters
	}
	return false
}

// voiceForSpeech returns the voice Hermes speaks with, as far as it is known, asking Hermes when
// that was not done lately. It returns "" when it cannot be found out or Hermes speaks through a
// service this app knows nothing about; then every text is simply tried.
func (c *Core) voiceForSpeech() string {
	c.mu.Lock()
	voice, at := c.voiceKnown, c.voiceKnownAt
	c.mu.Unlock()
	if !at.IsZero() && time.Since(at) < 3*time.Minute {
		return voice
	}
	provider, v, err := c.SpeechVoice()
	if err != nil {
		return voice // keep what was known; do not ask again for a moment
	}
	if provider != "edge" {
		v = ""
	}
	c.mu.Lock()
	c.voiceKnown, c.voiceKnownAt = v, time.Now()
	c.mu.Unlock()
	return v
}
