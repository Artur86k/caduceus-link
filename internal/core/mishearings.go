package core

import "strings"

// Speech recognition of the Whisper family was trained on subtitled videos. Given a noise, a
// clipped word or silence, it sometimes "hears" what such videos end with: thanks for watching,
// a call to subscribe, a subtitle credit. Hermes filters the English ones. These are the ones in
// the other languages of the app. A phrase that contains any of them is taken as no words at all,
// because nobody says them to an assistant (the list keeps to phrases that are credits or sign-offs,
// not single words somebody might really use), and passing them on would send nonsense to Hermes or
// stop it in mid-sentence.
var mishearings = []string{
	// English, beyond what Hermes already drops
	"thanks for watching", "thank you for watching", "subscribe to my channel", "subscribe to the channel",
	"subtitles by", "amara.org",
	// Russian
	"подписывайтесь на канал", "подписывайтесь на наш канал", "спасибо за просмотр", "продолжение следует",
	"субтитры сделал", "субтитры создавал", "субтитры подготов", "редактор субтитров",
	"ставьте лайк", "до новых встреч",
	// Ukrainian
	"дякую за перегляд", "дякуємо за перегляд", "підписуйтесь на канал", "підписуйтеся на канал",
	"субтитри зробив", "субтитри створив", "далі буде",
	// German
	"untertitel der amara", "untertitel im auftrag", "untertitel von", "untertitelung des", "vielen dank fürs zuschauen", "danke fürs zuschauen", "abonniert den kanal", "bis zum nächsten mal",
	// Spanish
	"subtítulos realizados", "subtítulos por", "subtítulos de la comunidad", "gracias por ver", "suscríbete al canal", "suscribete al canal",
	// French
	"sous-titres réalisés", "sous-titres par", "sous-titrage", "merci d'avoir regardé", "abonnez-vous à la chaîne",
	// Chinese
	"字幕由", "字幕提供", "字幕制作", "谢谢观看", "感谢观看", "谢谢收看", "请订阅", "请不吝点赞", "下期再见",
}

// withoutMishearings returns what was heard, or nothing when it is one of the known mishearings.
func withoutMishearings(text string) string {
	low := strings.ToLower(text)
	for _, m := range mishearings {
		if strings.Contains(low, m) {
			return ""
		}
	}
	return text
}
