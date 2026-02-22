package render

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/amrmahdi/bkslow/internal/buildkite"
	"golang.org/x/term"
)

// ANSI color codes
const (
	AnsiReset   = "\033[0m"
	AnsiRed     = "\033[31m"
	AnsiGreen   = "\033[32m"
	AnsiYellow  = "\033[33m"
	AnsiMagenta = "\033[35m"
	AnsiGray    = "\033[90m"
)

// StateColor returns the ANSI color code for a given job/section state.
func StateColor(state string) string {
	switch state {
	case "passed":
		return AnsiGreen
	case "failed", "timed_out":
		return AnsiRed
	case "running", "assigned":
		return AnsiYellow
	case "canceled", "canceling":
		return AnsiMagenta
	case "soft_failed":
		return AnsiYellow
	default:
		return AnsiGray
	}
}

// StateLabel returns the display label for notable job states.
func StateLabel(state string) string {
	switch state {
	case "failed":
		return "FAIL"
	case "timed_out":
		return "T/O"
	case "canceled", "canceling":
		return "CNCL"
	case "running":
		return "RUN"
	case "soft_failed":
		return "SFAIL"
	default:
		return ""
	}
}

// GetTermWidth returns the current terminal width, defaulting to 120.
func GetTermWidth() int {
	w, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 {
		return 120
	}
	return w
}

// FormatDuration returns a human-readable duration string with spaces between
// hour/minute/second components (used in headers and footers).
func FormatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Second {
		return "0s"
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		if s > 0 {
			return fmt.Sprintf("%dh %dm %ds", h, m, s)
		}
		if m > 0 {
			return fmt.Sprintf("%dh %dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	}
	if m > 0 {
		if s > 0 {
			return fmt.Sprintf("%dm%02ds", m, s)
		}
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

// FormatDurationCompact returns a compact duration (no spaces, used in axis labels).
func FormatDurationCompact(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Second {
		return "0s"
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		if m > 0 {
			return fmt.Sprintf("%dh%02dm", h, m)
		}
		return fmt.Sprintf("%dh", h)
	}
	if m > 0 {
		if s > 0 {
			return fmt.Sprintf("%dm%02ds", m, s)
		}
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

// RenderWaterfall produces the full waterfall chart as a string.
func RenderWaterfall(tl buildkite.Timeline, termWidth int, maxNameWidth int) string {
	var buf strings.Builder

	// Header
	fmt.Fprintf(&buf, "Build #%d - %s (%s) - Total: %s\n",
		tl.BuildNumber, tl.OrgPipeline, tl.State, FormatDuration(tl.TotalDur))
	fmt.Fprintf(&buf, "Branch: %s | Commit: %s\n\n", tl.Branch, tl.Commit)

	if len(tl.Entries) == 0 {
		buf.WriteString("No jobs to display.\n")
		return buf.String()
	}

	// Calculate name column width (fit longest name, capped at maxNameWidth)
	nameColWidth := len("Job Name")
	for _, e := range tl.Entries {
		if len(e.Name) > nameColWidth {
			nameColWidth = len(e.Name)
		}
	}
	if nameColWidth > maxNameWidth {
		nameColWidth = maxNameWidth
	}

	// Duration column width (fit longest formatted duration)
	durColWidth := len("Duration")
	for _, e := range tl.Entries {
		if d := len(FormatDuration(e.TotalDur)); d > durColWidth {
			durColWidth = d
		}
	}

	// Chart width = remaining space after name| and duration columns
	// Layout: [nameCol]|[chartArea] [durCol]
	rightWidth := termWidth - nameColWidth - 1
	if rightWidth < durColWidth+12 {
		rightWidth = durColWidth + 12
	}
	chartWidth := rightWidth - durColWidth - 1
	if chartWidth < 10 {
		chartWidth = 10
	}

	// Axis header
	axisStr := renderAxis(tl.TotalDur, chartWidth)
	fmt.Fprintf(&buf, "%-*s\u2502%s %*s\n", nameColWidth, "Job Name", axisStr, durColWidth, "Duration")

	// Separator
	fmt.Fprintf(&buf, "%s\u253c%s\n", strings.Repeat("\u2500", nameColWidth), strings.Repeat("\u2500", rightWidth))

	// Job rows
	for _, e := range tl.Entries {
		name := e.Name
		if len(name) > nameColWidth {
			name = name[:nameColWidth-1] + "\u2026"
		}
		barStr := renderBar(e, tl.TotalDur, chartWidth)
		dur := FormatDuration(e.TotalDur)
		fmt.Fprintf(&buf, "%-*s\u2502%s %*s\n", nameColWidth, name, barStr, durColWidth, dur)
	}

	// Legend & footer
	buf.WriteString("\n")
	renderLegend(&buf, tl.Entries)
	fmt.Fprintf(&buf, "Total jobs: %d | %s\n", len(tl.Entries), FormatDuration(tl.TotalDur))

	return buf.String()
}

// renderAxis builds the time-axis label string for the chart header.
func renderAxis(totalDur time.Duration, chartWidth int) string {
	if chartWidth < 20 || totalDur == 0 {
		return strings.Repeat(" ", chartWidth)
	}

	numTicks := 5
	if chartWidth < 40 {
		numTicks = 3
	}

	axis := []byte(strings.Repeat(" ", chartWidth))
	lastEnd := 0

	for i := 0; i < numTicks; i++ {
		frac := float64(i) / float64(numTicks-1)
		pos := int(frac * float64(chartWidth-1))
		dur := time.Duration(frac * float64(totalDur))
		label := FormatDurationCompact(dur)

		// Right-align the last label so it doesn't overflow
		if i == numTicks-1 {
			altPos := chartWidth - len(label)
			if altPos > lastEnd {
				pos = altPos
			}
		}

		if pos < lastEnd {
			continue
		}

		for j := 0; j < len(label) && pos+j < chartWidth; j++ {
			axis[pos+j] = label[j]
		}
		lastEnd = pos + len(label) + 1
	}

	return string(axis)
}

// renderBar produces one job's waterfall bar (queue + exec) with ANSI colors.
func renderBar(e buildkite.TimelineEntry, totalDur time.Duration, chartWidth int) string {
	if totalDur == 0 || chartWidth <= 0 {
		return strings.Repeat(" ", chartWidth)
	}

	scale := float64(chartWidth) / float64(totalDur)

	queuePos := int(float64(e.QueueStart) * scale)
	execStartPos := int(float64(e.ExecStart) * scale)
	execEndPos := int(float64(e.ExecEnd) * scale)

	clamp := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}

	queuePos = clamp(queuePos, 0, chartWidth-1)
	execStartPos = clamp(execStartPos, 0, chartWidth)
	execEndPos = clamp(execEndPos, 0, chartWidth)

	// Guarantee minimum 1-char bar for non-zero segments
	if e.QueueDur > 0 && execStartPos <= queuePos {
		execStartPos = queuePos + 1
	}
	if e.ExecDur > 0 && execEndPos <= execStartPos {
		execEndPos = execStartPos + 1
	}

	// Re-clamp after minimum-width adjustment
	execStartPos = clamp(execStartPos, 0, chartWidth)
	execEndPos = clamp(execEndPos, 0, chartWidth)

	var result strings.Builder

	// Leading spaces
	if queuePos > 0 {
		result.WriteString(strings.Repeat(" ", queuePos))
	}

	// Queue segment (light shade in gray)
	queueLen := execStartPos - queuePos
	if queueLen > 0 {
		result.WriteString(AnsiGray)
		result.WriteString(strings.Repeat("\u2591", queueLen))
		result.WriteString(AnsiReset)
	}

	// Execution segment (dark shade in state color)
	execLen := execEndPos - execStartPos
	if execLen > 0 {
		result.WriteString(StateColor(e.State))
		result.WriteString(strings.Repeat("\u2593", execLen))
		result.WriteString(AnsiReset)
	}

	// State label for notable states (FAIL, RUN, etc.)
	usedWidth := execEndPos
	if label := StateLabel(e.State); label != "" {
		labelStr := "  " + label
		if usedWidth+len(labelStr) <= chartWidth {
			result.WriteString(StateColor(e.State))
			result.WriteString(labelStr)
			result.WriteString(AnsiReset)
			usedWidth += len(labelStr)
		}
	}

	// Trailing spaces to fill chartWidth
	if remaining := chartWidth - usedWidth; remaining > 0 {
		result.WriteString(strings.Repeat(" ", remaining))
	}

	return result.String()
}

// renderLegend writes the color legend line.
func renderLegend(buf *strings.Builder, entries []buildkite.TimelineEntry) {
	counts := make(map[string]int)
	for _, e := range entries {
		s := e.State
		switch s {
		case "timed_out":
			s = "failed"
		case "canceling":
			s = "canceled"
		case "assigned":
			s = "running"
		}
		counts[s]++
	}

	fmt.Fprintf(buf, "%s\u2591\u2591\u2591%s queue/wait", AnsiGray, AnsiReset)
	for _, state := range []string{"passed", "failed", "soft_failed", "running", "canceled", "skipped"} {
		if n, ok := counts[state]; ok {
			c := StateColor(state)
			fmt.Fprintf(buf, "  %s\u2593\u2593\u2593%s %s (%d)", c, AnsiReset, state, n)
		}
	}
	buf.WriteString("\n")
}
