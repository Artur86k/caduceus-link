package voicelang

import (
	"strings"
	"unicode"
)

// ShortReply is a plain answer that can travel back with its audio in one
// response. Leave formatting, multiple clauses and longer text to the
// phone's speech filter and streaming phrase splitter.
func ShortReply(text string) bool {
	text = strings.TrimSpace(text)
	if len(text) > 168 {
		return false
	}
	text = strings.TrimRight(text, ".!?。！？")
	weight := 0
	for _, r := range text {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && !strings.ContainsRune(" ’'-", r) {
			return false
		}
		if unicode.Is(unicode.Han, r) {
			weight += 3
		} else {
			weight++
		}
	}
	return weight > 0 && weight <= 40
}

// InlineVoice stays between the client and the paired PC. The random tag
// distinguishes audio from comments returned by the upstream model server.
type InlineVoice struct {
	Tag    string            `json:"tag"`
	Voices map[string]string `json:"voices"`
}

type InlineAudio struct {
	Voice string `json:"voice"`
	Text  string `json:"text"`
	MP3   []byte `json:"mp3"`
}
