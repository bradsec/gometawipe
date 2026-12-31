package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBanner(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	plain := banner(true)
	if strings.Contains(plain, "\x1b") || !strings.HasPrefix(plain, "\n  █") || !strings.HasSuffix(plain, "█\n\n GoMetaWipe "+buildVersion()+"\n") {
		t.Fatal("expected indented plain artwork with version below")
	}
	for line := range strings.Lines(plain) {
		if n := utf8.RuneCountInString(strings.TrimSuffix(line, "\n")); n > 40 {
			t.Errorf("banner line is %d columns wide, want at most 40", n)
		}
	}
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	ansi := regexp.MustCompile("\x1b\\[[0-9;]+m")
	for _, tc := range []struct{ term, color, code string }{
		{"xterm", "", "96m"}, {"xterm-256color", "", "38;5;38m"}, {"xterm", "truecolor", "38;2;0;175;215m"}, {"xterm", "24bit", "38;2;0;175;215m"}, {"dumb", "truecolor", ""},
	} {
		t.Setenv("TERM", tc.term)
		t.Setenv("COLORTERM", tc.color)
		got := banner(true)
		if !strings.Contains(got, tc.code) || ansi.ReplaceAllString(got, "") != plain || banner(false) != plain || tc.term == "dumb" && got != plain {
			t.Errorf("unexpected banner for %v", tc)
		}
	}
}
