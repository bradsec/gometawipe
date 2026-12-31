package main

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// ui prints one line per file and, on a terminal, a progress bar below them.
type ui struct {
	w           io.Writer
	live, color bool
	total, done int
	width       int // columns used by the bar on screen
}

func newUI(f *os.File) *ui {
	terminal := isTerminal(f)
	return &ui{w: f, live: terminal && os.Getenv("TERM") != "dumb", color: useColor(terminal) && enableColor()}
}

var statusColors = map[string]string{"cleaned": "32", "already clean": "36", "skipped": "33", "failed": "31", "warning": "33"}

func (u *ui) line(status, text string) {
	u.clear()
	label := fmt.Sprintf("%-13s", status)
	if u.color {
		label = "\x1b[" + statusColors[status] + "m" + label + "\x1b[0m"
	}
	fmt.Fprintf(u.w, "  %s %s\n", label, text)
}

// file reports a finished file. The caller escapes untrusted text.
func (u *ui) file(status, text string) {
	u.line(status, text)
	u.done++
	u.draw()
}

func (u *ui) draw() {
	if !u.live || u.total < 2 {
		return
	}
	const cells = 30
	full := cells * u.done / u.total
	count := fmt.Sprintf("  %d/%d  %d%%", u.done, u.total, 100*u.done/u.total)
	u.width = 2 + cells + len(count)
	fmt.Fprint(u.w, "  ", strings.Repeat("█", full), strings.Repeat("░", cells-full), count)
}

func (u *ui) clear() {
	if u.width > 0 {
		fmt.Fprint(u.w, "\r", strings.Repeat(" ", u.width), "\r")
		u.width = 0
	}
}

func size(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
