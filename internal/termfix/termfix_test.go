package termfix

import "testing"

func TestAssumeDarkFromEnv(t *testing.T) {
	cases := []struct {
		name string
		bg   string
		fgbg string
		dark bool
	}{
		{name: "default", dark: true},
		{name: "explicit light", bg: "light", dark: false},
		{name: "explicit bright", bg: "BRIGHT", dark: false},
		{name: "explicit dark", bg: "dark", dark: true},
		{name: "unknown value falls through", bg: "purple", dark: true},
		{name: "colorfgbg light grey bg", fgbg: "0;15", dark: false},
		{name: "colorfgbg black bg", fgbg: "15;0", dark: true},
		{name: "colorfgbg dark blue bg", fgbg: "7;4", dark: true},
		{name: "colorfgbg garbage", fgbg: "abc", dark: true},
		{name: "explicit wins over colorfgbg", bg: "light", fgbg: "0;0", dark: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(BackgroundEnv, tc.bg)
			t.Setenv("COLORFGBG", tc.fgbg)
			if got := AssumeDark(); got != tc.dark {
				t.Fatalf("AssumeDark() = %v, want %v (bg=%q fgbg=%q)", got, tc.dark, tc.bg, tc.fgbg)
			}
		})
	}
}
