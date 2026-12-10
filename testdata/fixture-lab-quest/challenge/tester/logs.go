package main

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqseed"
)

//go:embed app.log
var peerLog string

func countLevels(log string) counts {
	var n counts
	for _, line := range strings.Split(log, "\n") {
		if f := strings.Fields(line); len(f) > 1 {
			if i := slices.Index(levels, f[1]); i >= 0 {
				n[i]++
			}
		}
	}
	return n
}

var levels = []string{"ERROR", "INFO", "WARN"}

// counts follows the order of levels.
type counts [3]int

type countLine struct {
	level string
	n     int
}

func (l countLine) String() string {
	return fmt.Sprintf("%s %d", l.level, l.n)
}

func (c counts) lines() []countLine {
	lines := make([]countLine, len(levels))
	for i, level := range levels {
		lines[i] = countLine{level, c[i]}
	}
	return lines
}

func (c counts) String() string {
	return fmt.Sprintf("ERROR %d\nINFO %d\nWARN %d", c[0], c[1], c[2])
}

// seededLog makes lines of "<timestamp> <LEVEL> <text>" with no final newline.
// At least one INFO line, and now and then another, says "error" or "ERROR" in its text.
func seededLog(t *rqkit.T, lines int) (string, counts) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rqseed.Ints(t, 1, 0, 30_000_000)[0]) * time.Second)
	trap := rqseed.Ints(t, 1, 0, lines-1)[0]
	var log strings.Builder
	var n counts
	for i := range lines {
		level := rqseed.Pick(t, levels)
		words := rqseed.Words(t, 2)
		if i == trap {
			level = "INFO"
		}
		switch {
		case i == trap:
			words = []string{words[0], "error", "ERROR", words[1]}
		case level == "INFO" && t.Rand().IntN(8) == 0:
			words = []string{words[0], rqseed.Pick(t, []string{"error", "ERROR"}), words[1]}
		}
		at = at.Add(time.Duration(1+t.Rand().IntN(90)) * time.Second)
		if i > 0 {
			log.WriteByte('\n')
		}
		fmt.Fprintf(&log, "%s %s %s", at.Format(time.RFC3339), level, strings.Join(words, " "))
		n[slices.Index(levels, level)]++
	}
	return log.String(), n
}
