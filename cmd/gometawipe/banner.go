package main

import (
	"os"
	"runtime/debug"
	"strings"
)

// artwork has horizontal gaps through "Wipe", as if it is being wiped away.
// web/banner.svg and web/wordmark.svg have the same gaps.
const artwork = ` ██████
███      ▄██████▄
███ ████ ███  ███
███  ███ ███  ███
 ███████ ▀██████▀

█████████            ███
███ ██ ███ ▄██████▄ ██████  ██████▄
███ ██ ███ ███▄▄███  ███    ▄▄▄▄███
███    ███ ███▀▀▀▀▀  ███   ███▀▀███
███    ███ ▀███████  ▀████ ▀███████

▄▄▄    ▄▄▄ ███
███    ███ ▄▄▄ ▄▄▄▄▄▄▄   ▄▄▄▄▄▄
███ ▄▄ ███ ██▄ ▄▄▄  ▄▄▄ ▄▄▄  ▄▄▄
███ ██ ███ ███ ███  ▄▄▄ ▄▄▄▄▄▄▄▄
▀██▄██ ▀▀▀ ▀▀▀ ▀▀▀  ▀▀▀ ▀▀▀
 ▀▀▀▀▀▀▀▀  ▀▀▀ ███▀▀▀▀   ▀▀▀▀▀▀▀
               ███`

// buildVersion returns the version Go recorded in the binary, which comes from
// the git tag or the module version, or "dev" when there is none.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	return info.Main.Version
}

func useColor(terminal bool) bool {
	_, noColor := os.LookupEnv("NO_COLOR")
	return terminal && !noColor && os.Getenv("TERM") != "dumb"
}

func banner(terminal bool) string {
	var cyan, reset string
	if useColor(terminal) {
		term, color := os.Getenv("TERM"), os.Getenv("COLORTERM")
		switch {
		case color == "truecolor" || color == "24bit":
			cyan = "\x1b[38;2;0;175;215m"
		case strings.Contains(term, "256color"):
			cyan = "\x1b[38;5;38m"
		default:
			cyan = "\x1b[96m"
		}
		reset = "\x1b[0m"
	}
	art := strings.ReplaceAll(artwork, "\n", reset+"\n "+cyan)
	return "\n " + cyan + art + reset + "\n\n GoMetaWipe " + buildVersion() + "\n"
}
