package core

import "testing"

func TestKnownMishearingsAreDropped(t *testing.T) {
	for _, s := range []string{
		"Подписывайтесь на канал и подписывайтесь на наш канал!",
		"Субтитры сделал DimaTorzok",
		"Дякую за перегляд!",
		"Untertitel der Amara.org-Community",
		"¡Gracias por ver el vídeo!",
		"Sous-titres réalisés par la communauté d'Amara.org",
		"谢谢观看",
		"Thanks for watching!",
	} {
		if got := withoutMishearings(s); got != "" {
			t.Errorf("%q was kept as %q", s, got)
		}
	}
	for _, s := range []string{"Стоп. Спасибо.", "Как называется столица Франции?", "Скільки днів у високосному році?", "Wie viele Tage hat ein Schaltjahr?", "Stop."} {
		if got := withoutMishearings(s); got != s {
			t.Errorf("%q was changed to %q", s, got)
		}
	}
}
