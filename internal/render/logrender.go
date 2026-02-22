package render

import (
	"fmt"
	"strings"
	"time"

	"github.com/amrmahdi/bkslow/internal/buildkite"
	"github.com/amrmahdi/bkslow/internal/logparse"
)

// RenderLogAnalysis produces a waterfall chart of log section timings.
func RenderLogAnalysis(analysis *logparse.LogAnalysis, buildMeta buildkite.Timeline, termWidth int) string {
	var buf strings.Builder

	// Header
	color := StateColor(analysis.JobState)
	fmt.Fprintf(&buf, "Build #%d - %s - %s (%s%s%s) - Total: %s\n",
		buildMeta.BuildNumber, buildMeta.OrgPipeline,
		analysis.JobName, color, analysis.JobState, AnsiReset,
		FormatDuration(analysis.TotalDur))
	fmt.Fprintf(&buf, "Branch: %s | Commit: %s\n\n", buildMeta.Branch, buildMeta.Commit)

	if len(analysis.Sections) == 0 {
		buf.WriteString("No sections to display.\n")
		return buf.String()
	}

	// Calculate name column width — allow up to 60% of terminal for names,
	// keeping at least 30 chars for chart + duration
	maxNameWidth := termWidth*40/100 - 1
	if maxNameWidth < 30 {
		maxNameWidth = 30
	}
	nameColWidth := len("Section")
	for _, s := range analysis.Sections {
		if len(s.Name) > nameColWidth {
			nameColWidth = len(s.Name)
		}
	}
	if nameColWidth > maxNameWidth {
		nameColWidth = maxNameWidth
	}

	// Duration column width
	durColWidth := len("Duration")
	for _, s := range analysis.Sections {
		if d := len(FormatDuration(s.Duration)); d > durColWidth {
			durColWidth = d
		}
	}

	// Chart width = remaining space after name| and duration columns
	rightWidth := termWidth - nameColWidth - 1
	if rightWidth < durColWidth+12 {
		rightWidth = durColWidth + 12
	}
	chartWidth := rightWidth - durColWidth - 1
	if chartWidth < 10 {
		chartWidth = 10
	}

	// Axis header
	axisStr := renderAxis(analysis.TotalDur, chartWidth)
	fmt.Fprintf(&buf, "%-*s\u2502%s %*s\n", nameColWidth, "Section", axisStr, durColWidth, "Duration")

	// Separator
	fmt.Fprintf(&buf, "%s\u253c%s\n", strings.Repeat("\u2500", nameColWidth), strings.Repeat("\u2500", rightWidth))

	// Section rows
	for _, s := range analysis.Sections {
		name := s.Name
		if len(name) > nameColWidth {
			name = name[:nameColWidth-1] + "\u2026"
		}

		// Color bar by per-section state if available, else by job state
		barColor := color
		if s.State != "" {
			barColor = StateColor(s.State)
		}

		barStr := renderSectionBar(s, analysis.TotalDur, chartWidth, barColor)
		dur := FormatDuration(s.Duration)

		// State label for notable states
		label := ""
		if s.State == "failed" {
			label = StateColor("failed") + "  FAIL" + AnsiReset
		} else if s.State == "skipped" {
			label = StateColor("skipped") + "  SKIP" + AnsiReset
		}

		fmt.Fprintf(&buf, "%-*s\u2502%s %*s%s\n", nameColWidth, name, barStr, durColWidth, dur, label)
	}

	// Legend & footer
	buf.WriteString("\n")
	renderLogLegend(&buf, analysis.Sections)
	fmt.Fprintf(&buf, "Total: %d sections | %s\n", len(analysis.Sections), FormatDuration(analysis.TotalDur))

	// Errors section
	if len(analysis.ErrorLines) > 0 {
		fmt.Fprintf(&buf, "\n%sErrors:%s\n", AnsiRed, AnsiReset)
		sepWidth := termWidth
		if sepWidth > 80 {
			sepWidth = 80
		}
		fmt.Fprintf(&buf, "%s%s%s\n", AnsiGray, strings.Repeat("\u2500", sepWidth), AnsiReset)
		for _, line := range analysis.ErrorLines {
			if len(line) > termWidth-2 {
				line = line[:termWidth-5] + "..."
			}
			fmt.Fprintf(&buf, "  %s%s%s\n", AnsiRed, line, AnsiReset)
		}
	}

	// Exit status
	if analysis.ExitStatus != nil {
		exitColor := AnsiGreen
		if *analysis.ExitStatus != 0 {
			exitColor = AnsiRed
		}
		fmt.Fprintf(&buf, "  %sExit status: %d%s\n", exitColor, *analysis.ExitStatus, AnsiReset)
	}

	return buf.String()
}

// renderSectionBar produces one section's waterfall bar positioned at its start time.
func renderSectionBar(s logparse.LogSection, totalDur time.Duration, chartWidth int, barColor string) string {
	if totalDur == 0 || chartWidth <= 0 {
		return strings.Repeat(" ", chartWidth)
	}

	scale := float64(chartWidth) / float64(totalDur)

	startPos := int(float64(s.Start) * scale)
	endPos := int(float64(s.Start+s.Duration) * scale)

	clamp := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}

	startPos = clamp(startPos, 0, chartWidth)
	endPos = clamp(endPos, 0, chartWidth)

	// Guarantee minimum 1-char bar for non-zero duration
	if s.Duration > 0 && endPos <= startPos {
		endPos = startPos + 1
		if endPos > chartWidth {
			endPos = chartWidth
			startPos = chartWidth - 1
		}
	}

	var result strings.Builder

	// Leading spaces
	if startPos > 0 {
		result.WriteString(strings.Repeat(" ", startPos))
	}

	// Bar segment
	barLen := endPos - startPos
	if barLen > 0 {
		result.WriteString(barColor)
		result.WriteString(strings.Repeat("\u2593", barLen))
		result.WriteString(AnsiReset)
	}

	// Trailing spaces
	if remaining := chartWidth - endPos; remaining > 0 {
		result.WriteString(strings.Repeat(" ", remaining))
	}

	return result.String()
}

// renderLogLegend writes the color legend for log section states.
func renderLogLegend(buf *strings.Builder, sections []logparse.LogSection) {
	counts := make(map[string]int)
	for _, s := range sections {
		state := s.State
		if state == "" {
			state = "section"
		}
		counts[state]++
	}

	for _, state := range []string{"passed", "failed", "skipped", "section"} {
		if n, ok := counts[state]; ok {
			c := StateColor(state)
			fmt.Fprintf(buf, "%s\u2593\u2593\u2593%s %s (%d)  ", c, AnsiReset, state, n)
		}
	}
	buf.WriteString("\n")
}

// RenderRawLog strips ANSI codes from the raw log and returns clean text.
func RenderRawLog(raw string) string {
	return logparse.StripANSI(raw)
}
