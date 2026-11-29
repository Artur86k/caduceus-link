package core

import (
	"math"
	"sort"
)

// Telling the speaker from the leftovers of the app's own voice.
//
// A phone that takes its own voice out of the microphone leaves a faint rustle behind, and so
// does a quiet room. Speech recognition of the Whisper family, given a rustle, sometimes answers
// with a polite phrase such as "Thank you very much." The app then stops reading in the middle
// of a story, because "the user said something". Lists of such phrases do not help: a person may
// well say them.
//
// What does tell the two apart is loudness. In the recordings the app's users shared, the person
// talking to the phone was 5 to 50 times louder than anything the phone left of its own voice,
// at a desk and in a car alike, and every invented phrase came from a sound below a tenth of the
// speaker's level. So the listener remembers how loud the speaker's own phrases are in this
// conversation and lets a sound through only if it is not far below that.

const (
	loudestWindowMs = 200 // the stretch of a phrase its loudness is measured over

	// A phrase that began while the app was speaking must reach this share of the speaker's
	// usual loudness. People who cut in are about as loud as usual; the phone may turn them down
	// somewhat while its loudspeaker is busy, which is why the share is not higher.
	shareOverVoice = 0.2
	// In silence the same share is asked. A tenth was tried first and was too little: a rustle
	// at just over a tenth of the speaker's level came back as "Thank you very much."
	shareInSilence = 0.2
	// But a sound this loud (of 32768) is always looked up in silence. Somebody who began with
	// the phone at their mouth and then put it on the table is far quieter than before and must
	// not be shut out. No rustle that was turned into words reached even half of this.
	alwaysHeardInSilence = 600.0
	// While the app speaks, a single frame counts as speech only from this share on. It keeps
	// the leftovers from starting a phrase at all, which would make the app pause for nothing.
	shareOfFrame = 0.1
	// Before the speaker has said anything, a phrase over the app's voice must reach this level
	// (of 32768). The phone's leftovers stayed under it in every recording but the loudest bursts.
	leastOverVoiceUnknown = 250.0

	usualKept = 3 // how many of the speaker's last phrases the usual loudness is taken from
)

// loudest returns the level of the loudest fifth of a second of a sound. One loud stretch says
// more about who is speaking than the average, which the pauses between words pull down.
func loudest(samples []int16) float64 {
	window := loudestWindowMs / frameMs
	var energy []float64 // of each frame
	for i := 0; i+frameLen <= len(samples); i += frameLen {
		var sum float64
		for _, s := range samples[i : i+frameLen] {
			sum += float64(s) * float64(s)
		}
		energy = append(energy, sum/frameLen)
	}
	if len(energy) == 0 {
		if len(samples) == 0 {
			return 0
		}
		return rms(samples)
	}
	if len(energy) < window {
		window = len(energy)
	}
	var sum, best float64
	for i, e := range energy {
		sum += e
		if i >= window {
			sum -= energy[i-window]
		}
		if i >= window-1 && sum > best {
			best = sum
		}
	}
	return math.Sqrt(best / float64(window))
}

// usualOf returns the speaker's usual loudness: the middle one of the remembered phrases, or 0
// when the speaker has not said anything yet.
func usualOf(levels []float64) float64 {
	if len(levels) == 0 {
		return 0
	}
	s := append([]float64(nil), levels...)
	sort.Float64s(s)
	return s[len(s)/2]
}

// loudEnough says whether a phrase of this loudness can be the speaker.
func loudEnough(level, usual float64, overVoice bool) bool {
	switch {
	case usual <= 0:
		return !overVoice || level >= leastOverVoiceUnknown
	case overVoice:
		return level >= usual*shareOverVoice
	default:
		return level >= math.Min(usual*shareInSilence, alwaysHeardInSilence)
	}
}
