package core

import "testing"

func TestWhichVoiceReadsWhichText(t *testing.T) {
	ru, zh, en, mixed := "В високосном году 366 дней.", "闰年有三百六十六天。", "A leap year has 366 days.", "Это называется leap year."
	for _, c := range []struct {
		voice, text string
		want        bool
	}{
		{"en-US-AriaNeural", en, true}, {"en-US-AriaNeural", ru, false}, {"en-US-AriaNeural", zh, false},
		{"de-DE-KatjaNeural", en, true}, {"de-DE-KatjaNeural", ru, false},
		{"ru-RU-SvetlanaNeural", ru, true}, {"uk-UA-PolinaNeural", ru, true}, {"uk-UA-PolinaNeural", zh, false},
		{"zh-CN-XiaoxiaoNeural", zh, true}, {"zh-CN-XiaoxiaoNeural", ru, false}, {"zh-CN-XiaoxiaoNeural", en, true},
		{"en-US-AvaMultilingualNeural", ru, true}, {"en-US-AvaMultilingualNeural", zh, true},
		{"en-US-AriaNeural", mixed, false}, {"", ru, true}, {"en-US-AriaNeural", "366", true},
	} {
		if got := voiceReads(c.voice, c.text); got != c.want {
			t.Errorf("voiceReads(%q, %q) = %v, want %v", c.voice, c.text, got, c.want)
		}
	}
}
