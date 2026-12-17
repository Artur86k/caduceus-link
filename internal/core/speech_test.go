package core

import (
	"strings"
	"testing"
)

func TestLocalOpeningPhrase(t *testing.T) {
	text := "We can start speaking before this very long sentence reaches the very last word"
	for _, mode := range []string{"fast", "balanced", "quality", ""} {
		s := &speech{mode: mode}
		for _, r := range text {
			s.pending += string(r)
			s.cut(false)
		}
		if mode == "fast" || mode == "balanced" {
			if len(s.pieces) != 1 || len(s.pieces[0].text) > 48 {
				t.Fatalf("%s needs an early, bounded first phrase", mode)
			}
		} else if len(s.pieces) != 0 {
			t.Fatalf("%s must keep natural sentence breaks", mode)
		}
		s.cut(true)
		var parts []string
		for _, p := range s.pieces {
			parts = append(parts, p.text)
		}
		if strings.Join(parts, " ") != text {
			t.Fatal(mode, parts)
		}
	}
}

func pieces(text string) []string {
	s := &speech{}
	s.pending = text
	s.cut(true)
	var out []string
	for _, p := range s.pieces {
		out = append(out, p.text)
	}
	return out
}

func TestAnswerIsCutIntoPieces(t *testing.T) {
	got := pieces("Лови три короткие. 1. Солдат, который не знал, что война закончилась, жил в лесу тридцать лет. Он выходил только ночью. 2. Маяк. Смотритель зажигал огонь каждый вечер, и корабли шли мимо скал.")
	if len(got) < 2 || got[0] != "Лови три короткие." {
		t.Fatalf("first piece should be the first sentence, got %q", got)
	}
	for _, p := range got {
		if p == "1." || p == "2." {
			t.Fatalf("a list number became a piece of its own: %q", got)
		}
	}
	// Nothing may be lost or doubled.
	joined := ""
	for _, p := range got {
		joined += p + " "
	}
	want := "Лови три короткие. 1. Солдат, который не знал, что война закончилась, жил в лесу тридцать лет. Он выходил только ночью. 2. Маяк. Смотритель зажигал огонь каждый вечер, и корабли шли мимо скал. "
	if joined != want {
		t.Fatalf("text changed:\n got %q\nwant %q", joined, want)
	}
}

func TestFirstPieceDoesNotWaitForALongSentence(t *testing.T) {
	s := &speech{}
	s.pending = "Once upon a time, in a small town by the northern sea where the cliffs fall into grey water, there lived"
	s.cut(false)
	if len(s.pieces) == 0 || len([]rune(s.pieces[0].text)) > 40 {
		t.Fatalf("a short opening clause should be spoken before the sentence ends, got %d pieces", len(s.pieces))
	}
}

func TestChineseIsCutWithoutSpaces(t *testing.T) {
	got := pieces("闰年有三百六十六天。平年有三百六十五天。")
	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
}

func TestSlowVoiceStartsWithAFewWords(t *testing.T) {
	s := &speech{slow: true}
	s.pending = "Хорошо, буду отвечать по-русски одним-двумя предложениями. Чем помочь?"
	s.cut(true)
	if len(s.pieces) < 3 || len([]rune(s.pieces[0].text)) > 34 {
		t.Fatalf("the first piece should be a few words, got %q", func() (o []string) {
			for _, p := range s.pieces {
				o = append(o, p.text)
			}
			return
		}())
	}
	joined := ""
	for _, p := range s.pieces {
		joined += p.text + " "
	}
	if joined != "Хорошо, буду отвечать по-русски одним-двумя предложениями. Чем помочь? " {
		t.Fatalf("text changed: %q", joined)
	}
}
