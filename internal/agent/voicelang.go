package agent

import (
	"strings"
	"unicode"
)

// Which language a piece of text is in, and which voice reads which part of it.
//
// A voice reads one language. Given text in another one it does not fall silent: it reads the
// foreign words by the rules of its own language, and what comes out cannot be understood.
// (Measured: the Russian voice says "README" and "Docker" as nonsense, the English voice does the
// same to Spanish and Italian.) So the language is found out first, each voice gets only what it
// can read, and text in a language without a voice on this PC is not read here at all.

// The little words of a language give it away. They are the commonest words of each, so a
// sentence of some length contains several of them.
var littleWords = map[string]string{
	"en": "the and is are of to in it you that this for with was on not have be what can will your from do my we they there here how",
	"de": "der die das und ist nicht ich ein eine zu mit auf für sie den von es sich dem auch wie wir aber sind oder wenn kann noch nur heute sehr hier",
	"fr": "le la les et est une un des pas que pour dans je vous nous il elle au du ce qui sur avec ne sont mais très de aujourd'hui c'est ici",
	"es": "el la los las y es un una que de en por para con no se su lo como más pero muy está hoy hace del al esto aquí",
	"it": "il lo la gli le e è un una che di in per con non si sono come ma più molto della del oggi anche questo qui",
	"pt": "o a os as e é um uma que de em por para com não se do da como mas mais muito está hoje você isso aqui",
	"nl": "de het een en is van niet ik je dat op te met voor zijn maar ook naar deze wat hier",
	"pl": "i w nie to się na że jest z do jak ale czy co tak już dla bardzo tutaj",
	"tr": "ve bir bu için ile de da ne çok ama değil var mı mi ben sen burada",
}

// Letters and signs that only one of these languages has: one of them settles it.
var sureLetters = map[string]string{
	"de": "ß",
	"fr": "œ",
	"es": "ñ¿¡",
	"pt": "ãõ",
	"pl": "łąęśźżćń",
	"tr": "ığş",
}

// Letters a language shares with languages that are not listed here, Finnish or Czech for one.
// They count only next to a little word of that language.
var ownLetters = map[string]string{
	"de": "äöü",
	"fr": "çêèëîïûù",
	"it": "àòìù",
	"pt": "âê",
}

var littleWordSets = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for lang, words := range littleWords {
		set := map[string]bool{}
		for _, w := range strings.Fields(words) {
			set[w] = true
		}
		out[lang] = set
	}
	return out
}()

// latinOrder decides between languages that score alike: the earlier one wins.
var latinOrder = []string{"en", "de", "fr", "es", "it", "pt", "nl", "pl", "tr"}

// latinLanguage tells the languages written in Latin letters apart. It returns "" when the text
// gives no hint at all, which is usual for a name or a single word.
func latinLanguage(text string) string {
	score := map[string]int{}
	lower := strings.ToLower(text)
	for _, w := range strings.FieldsFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' }) {
		for lang, set := range littleWordSets {
			if set[w] {
				score[lang] += 2
			}
		}
	}
	for _, r := range lower {
		if r < 0x80 {
			continue
		}
		for lang, letters := range sureLetters {
			if strings.ContainsRune(letters, r) {
				score[lang] += 3
			}
		}
		for lang, letters := range ownLetters {
			if score[lang] > 0 && strings.ContainsRune(letters, r) {
				score[lang]++
			}
		}
	}
	best, most := "", 0
	for _, lang := range latinOrder {
		if score[lang] > most {
			best, most = lang, score[lang]
		}
	}
	return best
}

// writing names the kind of letters a word is written in: "latin", "cyrillic", another name, or
// "" for something without letters.
func writing(text string) string {
	count := map[string]int{}
	for _, r := range text {
		if !unicode.IsLetter(r) {
			continue
		}
		switch {
		case unicode.Is(unicode.Latin, r):
			count["latin"]++
		case unicode.Is(unicode.Cyrillic, r):
			count["cyrillic"]++
		case unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r):
			count["kana"] += 4 // a little of it among Chinese characters means Japanese
		case unicode.Is(unicode.Han, r):
			count["han"] += 2
		case unicode.Is(unicode.Hangul, r):
			count["hangul"] += 2
		case unicode.Is(unicode.Arabic, r):
			count["arabic"]++
		case unicode.Is(unicode.Hebrew, r):
			count["hebrew"]++
		case unicode.Is(unicode.Greek, r):
			count["greek"]++
		case unicode.Is(unicode.Devanagari, r):
			count["devanagari"]++
		case unicode.Is(unicode.Thai, r):
			count["thai"]++
		case unicode.Is(unicode.Georgian, r):
			count["georgian"]++
		case unicode.Is(unicode.Armenian, r):
			count["armenian"]++
		default:
			count["other"]++
		}
	}
	best, most := "", 0
	for name, n := range count {
		if n > most || (n == most && name < best) {
			best, most = name, n
		}
	}
	return best
}

// A kind of writing that belongs to one language, or to one that stands for it here.
var writingLanguage = map[string]string{
	"han": "zh", "kana": "ja", "hangul": "ko", "arabic": "ar", "hebrew": "he", "greek": "el",
	"devanagari": "hi", "thai": "th", "georgian": "ka", "armenian": "hy",
}

// languageOf says in which language a piece of text is to be read: a code such as "ru" or "de",
// "" for text without letters or without any hint (a name, a number), and "?" for writing that
// is not known here.
func languageOf(text string) string {
	w := writing(text)
	var latin, cyrillic, marked int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Latin, r):
			latin++
			if r > 0x7f {
				marked++
			}
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		}
	}
	if (w == "latin" || w == "cyrillic") && latin > 0 && cyrillic > 0 {
		// Both kinds of letters. Counting them does not tell which language the sentence is in:
		// a Russian sentence about programs may hold more Latin letters than Russian ones. It is
		// the other language only when its little words are there too.
		w = "cyrillic"
		if latin >= cyrillic && latinLanguage(text) != "" {
			w = "latin"
		}
	}
	switch w {
	case "":
		return ""
	case "cyrillic":
		lower := strings.ToLower(text)
		switch {
		case strings.ContainsAny(lower, "әғқңөұүһ"):
			return "kk"
		case strings.ContainsRune(lower, 'ў'):
			return "be"
		case strings.ContainsAny(lower, "іїєґ"):
			return "uk"
		}
		return "ru"
	case "latin":
		if lang := latinLanguage(text); lang != "" {
			return lang
		}
		if marked*12 > latin || len(strings.Fields(text)) > 6 {
			// Letters with marks on them, or a long sentence without one little word that is
			// known here: a language this list does not have.
			return "?"
		}
		return ""
	default:
		if lang := writingLanguage[w]; lang != "" {
			return lang
		}
		return "?"
	}
}

// latinWritten reports whether a language is written in Latin letters, as far as it is known here.
func latinWritten(lang string) bool {
	_, ok := littleWords[lang]
	return ok
}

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
	main = languageOf(text)
	if main == "" {
		// No hint in the text itself. Latin letters after an answer in a Latin language stay
		// with that language; otherwise they are read as English, as names mostly are.
		switch {
		case writing(text) == "latin" && latinWritten(last):
			main = last
		case writing(text) == "latin":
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
	case latinWritten(main):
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
		kind := writing(w)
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
			lang := languageOf(w)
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
