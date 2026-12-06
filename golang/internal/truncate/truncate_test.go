package truncate

import "testing"

func TestAtSentence(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		limit int
		want  string
	}{
		{"shorter than limit", "Short text. More.", 50, "Short text. More."},
		{"cuts at next sentence end", "First one. Second one. Third one.", 12, "First one. Second one."},
		{"sentence ends exactly at limit", "First one. Second one.", 9, "First one."},
		{"ignores dots inside words", "Pi is 3.14 roughly! Done.", 7, "Pi is 3.14 roughly!"},
		{"question mark at end of text", "Is this it? Yes it is?", 15, "Is this it? Yes it is?"},
		{"no sentence end after limit", "First one. no end here", 12, "First one. no end here"},
		{"counts runes not bytes", "Ääää. Öööö. Üüüü.", 6, "Ääää. Öööö."},
		{"ellipsis", "Well… maybe later. Done.", 2, "Well…"},
		{"ellipsis inside word", "Wait…what now. Done.", 2, "Wait…what now."},
		{"interrobang", "Really‽ Yes. Done.", 2, "Really‽"},
		{"ideographic full stop", "今日は晴れ。明日は雨。", 2, "今日は晴れ。"},
		{"fullwidth exclamation mark", "すごい！本当に。", 1, "すごい！"},
		{"fullwidth question mark", "本当？はい。", 1, "本当？"},
		{"halfwidth ideographic full stop", "ﾃｽﾄ｡ﾃｽﾄ｡", 1, "ﾃｽﾄ｡"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := AtSentence(tt.text, tt.limit); got != tt.want {
				t.Errorf("AtSentence(%q, %d) = %q, want %q", tt.text, tt.limit, got, tt.want)
			}
		})
	}
}
