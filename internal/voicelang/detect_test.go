package voicelang

import "testing"

func TestNarrator(t *testing.T) {
	for text, want := range map[string]string{
		"A small boat drifted slowly":                         "en",
		"repeat a short passage they've provided.":            "en",
		"I felt cold.":                                        "en",
		"This is a quiet harbour.":                            "en",
		"Рыжая лиса по имени Мила жила":                       "ru",
		"Снег скрипел под Lapami, как сахар.":                 "ru",
		"Спокойной ночи.":                                     "ru",
		"Її дім стояв біля озера.":                            "uk",
		"小狐狸住在森林里。":                                           "zh",
		"Im Wald ist es still.":                               "de",
		"Il était une fois une petite fille.":                 "fr",
		"El mar estaba en calma.":                             "es",
		"A capital da França é Paris. Hoje o tempo está bom.": "pt",
	} {
		if got := Narrator(text); got != want {
			t.Errorf("%q: got %q want %q", text, got, want)
		}
	}
}
