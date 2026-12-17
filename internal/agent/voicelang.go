package agent

import (
	"strings"
	"unicode"

	"caduceus/internal/voicelang"
)

func cyrillicWritten(lang string) bool {
	return strings.Contains(" ru uk be kk bg sr mk mn ", " "+lang+" ")
}

// part is a stretch of text and the voice that reads it.
type part struct {
	Voice string `json:"voice"`
	Text  string `json:"text"`
}

// plan divides a piece of text among the voices. Most text gets one voice. Russian text with
// English words in it, or the other way round, is divided: each run of foreign words goes to the
// voice of that language when there is one. pick returns the voice for a language, or "".
// plan returns nil when there is no voice for the language of the text; main is that language.
func plan(text, last string, pick func(lang string) string) (parts []part, main string) {
	main = voicelang.Detect(text)
	if main == "" {
		// No hint in the text itself. Latin letters after an answer in a Latin language stay
		// with that language; otherwise they are read as English, as names mostly are.
		switch {
		case voicelang.Script(text) == "latin" && voicelang.Latin(last):
			main = last
		case voicelang.Script(text) == "latin":
			main = "en"
		default:
			main = last
		}
	}
	voice := pick(main)
	if voice == "" {
		return nil, main
	}
	home := ""
	switch {
	case voicelang.Latin(main):
		home = "latin"
	case cyrillicWritten(main):
		home = "cyrillic"
	default:
		return []part{{voice, text}}, main
	}

	// Every word is given to a voice: the main one, or another for a foreign word.
	words := strings.Fields(text)
	owner := make([]string, len(words)) // "" for a word without letters, which goes with its neighbours
	foreign := false
	for i, w := range words {
		kind := voicelang.Script(w)
		switch {
		case kind == "":
		case kind == home || (kind != "latin" && kind != "cyrillic"):
			owner[i] = voice
		default:
			letters := 0
			for _, r := range w {
				if unicode.IsLetter(r) {
					letters++
				}
			}
			lang := voicelang.Detect(w)
			if kind == "latin" {
				lang = "en" // a foreign word in Latin letters is nearly always English, or a name
			}
			other := pick(lang)
			if letters < 2 || other == "" {
				owner[i] = voice // too little to change the voice for, or nobody else to read it
			} else {
				owner[i] = other
				foreign = true
			}
		}
	}
	if !foreign {
		return []part{{voice, text}}, main
	}
	// Numbers and signs stay with the main voice, unless foreign words stand on both sides.
	for i := range words {
		if owner[i] != "" {
			continue
		}
		before, after := voice, voice
		for j := i - 1; j >= 0; j-- {
			if owner[j] != "" {
				before = owner[j]
				break
			}
		}
		for j := i + 1; j < len(words); j++ {
			if owner[j] != "" {
				after = owner[j]
				break
			}
		}
		if before == after {
			owner[i] = before
		} else {
			owner[i] = voice
		}
	}
	for i, w := range words {
		if n := len(parts); n > 0 && parts[n-1].Voice == owner[i] {
			parts[n-1].Text += " " + w
		} else {
			parts = append(parts, part{owner[i], w})
		}
	}
	return parts, main
}
