package logparse

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/buildkite/go-buildkite/v4"
)

// LogLine represents a single parsed log line.
type LogLine struct {
	Timestamp time.Time
	Content   string // after OSC extraction, may still have ANSI
	IsGroup   bool
}

// LogSection represents a named section of the log with timing info.
type LogSection struct {
	Name      string
	State     string        // "passed", "failed", "skipped", "" for group sections
	Start     time.Duration // relative to job start (first header time or first test)
	Duration  time.Duration
	Lines     int
	StartLine int // first line index in the raw log (inclusive)
	EndLine   int // last line index in the raw log (exclusive)
}

// LogAnalysis is the result of analyzing a job log.
type LogAnalysis struct {
	JobName    string
	JobState   string
	Sections   []LogSection
	TotalDur   time.Duration
	ErrorLines []string
	ExitStatus *int
}

// StripANSI removes all ANSI/OSC escape sequences from a string.
func StripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}

	var buf strings.Builder
	buf.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] != '\x1b' {
			buf.WriteByte(s[i])
			i++
			continue
		}
		i++ // skip ESC
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '[': // CSI sequence: skip until letter
			i++
			for i < len(s) && !isCSITerminator(s[i]) {
				i++
			}
			if i < len(s) {
				i++ // skip terminator letter
			}
		case ']': // OSC sequence: skip until BEL or ST
			i++
			for i < len(s) {
				if s[i] == '\x07' {
					i++
					break
				}
				if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
					i += 2
					break
				}
				i++
			}
		case '_', 'P', 'X', '^': // APC, DCS, SOS, PM: skip until ST
			i++
			for i < len(s) {
				if s[i] == '\x07' {
					i++
					break
				}
				if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
					i += 2
					break
				}
				i++
			}
		default:
			i++ // skip one char after ESC
		}
	}
	return buf.String()
}

func isCSITerminator(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// ParseLogLine extracts the OSC Buildkite timestamp and content from a raw log line.
// OSC format: \x1b_bk;t=<ms_timestamp>\x07<content>
func ParseLogLine(line string) LogLine {
	var ll LogLine

	// Check for Buildkite OSC timestamp envelope
	const prefix = "\x1b_bk;t="
	if strings.HasPrefix(line, prefix) {
		rest := line[len(prefix):]
		if idx := strings.IndexByte(rest, '\x07'); idx >= 0 {
			msStr := rest[:idx]
			if ms, err := strconv.ParseInt(msStr, 10, 64); err == nil {
				ll.Timestamp = time.Unix(0, ms*int64(time.Millisecond))
			}
			ll.Content = rest[idx+1:]
		} else {
			ll.Content = line
		}
	} else {
		ll.Content = line
	}

	// Check for group markers on the stripped content
	stripped := StripANSI(ll.Content)
	ll.IsGroup = strings.HasPrefix(stripped, "~~~ ") ||
		strings.HasPrefix(stripped, "--- ") ||
		strings.HasPrefix(stripped, "+++ ")

	return ll
}

// parseLineTimestamp extracts the [ISO timestamp] prefix from a log line content.
// Format: [2026-02-17T07:10:02Z] rest...
func parseLineTimestamp(content string) (time.Time, string) {
	s := StripANSI(content)
	if len(s) < 22 || s[0] != '[' {
		return time.Time{}, s
	}
	closeBracket := strings.IndexByte(s, ']')
	if closeBracket < 2 {
		return time.Time{}, s
	}
	tsStr := s[1:closeBracket]
	t, err := time.Parse(time.RFC3339, tsStr)
	if err != nil {
		// Try without timezone suffix
		t, err = time.Parse("2006-01-02T15:04:05Z", tsStr)
		if err != nil {
			return time.Time{}, s
		}
	}
	rest := s[closeBracket+1:]
	if len(rest) > 0 && rest[0] == ' ' {
		rest = rest[1:]
	}
	return t, rest
}

// isTestStartLine checks if a line starts a pytest test.
// Format: path/to/test.py::test_name[params] ...
// Returns "test_file.py::test_name[params]" as the test name.
func isTestStartLine(content string) (testName string, ok bool) {
	// Look for the :: separator that pytest uses
	idx := strings.Index(content, "::")
	if idx < 0 {
		return "", false
	}
	// Must have a .py file before ::
	before := content[:idx]
	if !strings.HasSuffix(before, ".py") {
		return "", false
	}
	after := content[idx+2:]
	// Extract just the test function name (up to first space)
	funcName := after
	if spaceIdx := strings.IndexByte(after, ' '); spaceIdx > 0 {
		funcName = after[:spaceIdx]
	}
	if funcName == "" {
		return "", false
	}
	// Use filename (not full path) + :: + function name
	fileName := before
	if slashIdx := strings.LastIndexByte(before, '/'); slashIdx >= 0 {
		fileName = before[slashIdx+1:]
	}
	return fileName + "::" + funcName, true
}

// isTestResultLine checks if a line is a standalone test result.
func isTestResultLine(content string) (state string, ok bool) {
	trimmed := strings.TrimSpace(content)
	switch trimmed {
	case "PASSED":
		return "passed", true
	case "FAILED":
		return "failed", true
	case "SKIPPED":
		return "skipped", true
	case "ERROR":
		return "failed", true
	case "XFAIL":
		return "passed", true
	case "XPASS":
		return "passed", true
	}
	return "", false
}

// Docker build step parsing regexes.
var (
	// Matches any #N <rest> line from docker buildkit output.
	dockerLineRe = regexp.MustCompile(`^#(\d+) (.+)$`)
	// Matches lines like: #5 DONE 42.9s
	dockerStepDoneRe = regexp.MustCompile(`^#(\d+) DONE (\d+\.?\d*)s$`)
)

// isDockerStepStart checks if a line starts a docker build step.
// Matches both bracketed formats (#N [stage M/N] COMMAND) and
// non-bracketed formats (#N exporting to image).
// Excludes DONE lines, progress lines (#N <float> ...), and markers like CACHED.
func isDockerStepStart(content string) (stepNum string, name string, ok bool) {
	m := dockerLineRe.FindStringSubmatch(content)
	if m == nil {
		return "", "", false
	}
	rest := m[2]

	// Skip DONE lines (handled by isDockerStepDone)
	if strings.HasPrefix(rest, "DONE ") {
		return "", "", false
	}

	// Skip progress lines: #N <float> <text> (e.g., "42.3 Reading package lists...")
	if len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
		return "", "", false
	}

	// Skip markers that aren't meaningful step names
	if rest == "CACHED" || rest == "..." {
		return "", "", false
	}

	displayName := rest
	if len(displayName) > 80 {
		displayName = displayName[:77] + "..."
	}
	return m[1], displayName, true
}

// isDockerStepDone checks if a line is a docker build step completion.
// Format: #N DONE Xs
// Returns the step number and duration in seconds.
func isDockerStepDone(content string) (stepNum string, durSeconds float64, ok bool) {
	m := dockerStepDoneRe.FindStringSubmatch(content)
	if m == nil {
		return "", 0, false
	}
	dur, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return "", 0, false
	}
	return m[1], dur, true
}

// dockerStepInfo tracks state during docker build parsing.
type dockerStepInfo struct {
	name       string
	doneTs     time.Time
	durSeconds float64
}

// parseDockerBuildSteps extracts individual docker build steps from
// `docker build --progress plain` output.
// Returns nil if fewer than 2 completed docker steps are found.
func parseDockerBuildSteps(lines []string, job buildkite.Job) *testParseResult {
	// First pass: collect step names and DONE info
	stepNames := make(map[string]string)        // stepNum -> display name
	stepDone := make(map[string]dockerStepInfo)  // stepNum -> done info

	for _, rawLine := range lines {
		ll := ParseLogLine(rawLine)
		// Strip ANSI, then strip [ISO timestamp] prefix if present
		stripped := strings.TrimSpace(StripANSI(ll.Content))
		lineTs, content := parseLineTimestamp(stripped)
		if content == stripped {
			content = stripped // no timestamp found, use as-is
		}

		// Best available timestamp: prefer OSC, fall back to [ISO]
		ts := ll.Timestamp
		if ts.IsZero() {
			ts = lineTs
		}

		if stepNum, name, ok := isDockerStepStart(content); ok {
			// Only record the first name seen for each step number
			if _, exists := stepNames[stepNum]; !exists {
				stepNames[stepNum] = name
			}
			continue
		}

		if stepNum, dur, ok := isDockerStepDone(content); ok {
			info := dockerStepInfo{
				durSeconds: dur,
				doneTs:     ts,
			}
			if name, exists := stepNames[stepNum]; exists {
				info.name = name
			}
			stepDone[stepNum] = info
		}
	}

	// Need at least 2 completed steps to use docker parsing
	if len(stepDone) < 2 {
		return nil
	}

	// Determine timeline origin
	var origin time.Time
	if job.StartedAt != nil {
		origin = job.StartedAt.Time
	}

	// Build sections from completed steps
	var sections []LogSection
	// Iterate in step number order for deterministic output
	maxStep := 0
	for numStr := range stepDone {
		n, _ := strconv.Atoi(numStr)
		if n > maxStep {
			maxStep = n
		}
	}

	for i := 0; i <= maxStep; i++ {
		numStr := strconv.Itoa(i)
		info, exists := stepDone[numStr]
		if !exists {
			continue
		}
		name := info.name
		if name == "" {
			name = "#" + numStr
		}

		dur := time.Duration(info.durSeconds * float64(time.Second))

		var start time.Duration
		if !info.doneTs.IsZero() && !origin.IsZero() {
			// Start time = end time - duration
			endOffset := info.doneTs.Sub(origin)
			start = endOffset - dur
			if start < 0 {
				start = 0
			}
		} else if !info.doneTs.IsZero() && origin.IsZero() {
			// Use first step's computed start as origin (set below)
			origin = info.doneTs.Add(-dur)
			start = 0
		}

		sections = append(sections, LogSection{
			Name:     name,
			Start:    start,
			Duration: dur,
		})
	}

	if len(sections) == 0 {
		return nil
	}

	// Total duration from job times, or span of steps
	var totalDur time.Duration
	if job.StartedAt != nil && job.FinishedAt != nil {
		totalDur = job.FinishedAt.Time.Sub(job.StartedAt.Time)
	}
	if totalDur == 0 {
		for _, s := range sections {
			end := s.Start + s.Duration
			if end > totalDur {
				totalDur = end
			}
		}
	}

	return &testParseResult{sections: sections, totalDur: totalDur}
}

// shellCmd tracks a `$ command` line seen during shell command parsing.
type shellCmd struct {
	name string
	ts   time.Time
}

// parseShellCommands extracts individual shell commands from Buildkite logs.
// Buildkite prefixes each executed command with `$ `. This parser uses OSC
// timestamps on those lines to compute per-command durations.
// Returns nil if fewer than 2 `$ ` lines with OSC timestamps are found.
func parseShellCommands(lines []string, job buildkite.Job) *testParseResult {
	var cmds []shellCmd
	var lastTs time.Time

	for _, rawLine := range lines {
		ll := ParseLogLine(rawLine)
		// Strip ANSI, then strip [ISO timestamp] prefix if present
		stripped := strings.TrimSpace(StripANSI(ll.Content))
		lineTs, content := parseLineTimestamp(stripped)
		if content == stripped {
			content = stripped
		}

		// Best available timestamp: prefer OSC, fall back to [ISO]
		ts := ll.Timestamp
		if ts.IsZero() {
			ts = lineTs
		}

		if strings.HasPrefix(content, "$ ") {
			cmdName := content[2:]
			if len(cmdName) > 80 {
				cmdName = cmdName[:77] + "..."
			}
			if !ts.IsZero() {
				cmds = append(cmds, shellCmd{name: cmdName, ts: ts})
			}
		}
		if !ts.IsZero() {
			lastTs = ts
		}
	}

	if len(cmds) < 2 {
		return nil
	}

	// Timeline origin
	var origin time.Time
	if job.StartedAt != nil {
		origin = job.StartedAt.Time
	} else {
		origin = cmds[0].ts
	}

	var sections []LogSection
	for i, cmd := range cmds {
		start := cmd.ts.Sub(origin)
		if start < 0 {
			start = 0
		}

		// Duration = next command's timestamp - this command's timestamp
		var dur time.Duration
		if i+1 < len(cmds) {
			dur = cmds[i+1].ts.Sub(cmd.ts)
		} else {
			// Last command: use job finish time or last OSC timestamp
			if job.FinishedAt != nil {
				dur = job.FinishedAt.Time.Sub(cmd.ts)
			} else if !lastTs.IsZero() && lastTs.After(cmd.ts) {
				dur = lastTs.Sub(cmd.ts)
			}
		}

		sections = append(sections, LogSection{
			Name:     cmd.name,
			Start:    start,
			Duration: dur,
		})
	}

	var totalDur time.Duration
	if job.StartedAt != nil && job.FinishedAt != nil {
		totalDur = job.FinishedAt.Time.Sub(job.StartedAt.Time)
	}
	if totalDur == 0 {
		for _, s := range sections {
			end := s.Start + s.Duration
			if end > totalDur {
				totalDur = end
			}
		}
	}

	return &testParseResult{sections: sections, totalDur: totalDur}
}

// AnalyzeLog parses a job log and produces a structured analysis.
// It first tries to extract individual test results (pytest format).
// If tests are found, it shows those as waterfall entries.
// Otherwise, it falls back to group-marker sections with HeaderTimes.
func AnalyzeLog(jobLog buildkite.JobLog, job buildkite.Job) *LogAnalysis {
	lines := strings.Split(jobLog.Content, "\n")

	analysis := &LogAnalysis{
		JobName:    job.Name,
		JobState:   job.State,
		ExitStatus: job.ExitStatus,
	}
	if analysis.JobName == "" {
		analysis.JobName = job.Label
	}
	if analysis.JobName == "" {
		analysis.JobName = job.ID
	}

	// Group sections (~~~, ---, +++ markers) match the Buildkite UI timeline.
	// Try them first; only fall back to specialized parsers when no groups exist.
	groupSections, groupTotalDur := parseGroupSections(lines, jobLog.HeaderTimes, job)

	if len(groupSections) >= 2 {
		// Multiple group sections — use them (matches Buildkite UI).
		analysis.Sections = groupSections
		analysis.TotalDur = groupTotalDur
	} else if tests := parseTestResults(lines, job); tests != nil && hasSufficientTiming(tests.sections, tests.totalDur) {
		analysis.Sections = tests.sections
		analysis.TotalDur = tests.totalDur
		for i := range analysis.Sections {
			analysis.Sections[i].StartLine = 0
			analysis.Sections[i].EndLine = len(lines)
		}
	} else if docker := parseDockerBuildSteps(lines, job); docker != nil {
		analysis.Sections = docker.sections
		analysis.TotalDur = docker.totalDur
		for i := range analysis.Sections {
			analysis.Sections[i].StartLine = 0
			analysis.Sections[i].EndLine = len(lines)
		}
	} else {
		// No group sections (or only 1) and no specialized matches.
		// Try shell commands, then fall back to the single group section if any.
		shell := parseShellCommands(lines, job)
		if shell != nil {
			analysis.Sections = shell.sections
			analysis.TotalDur = shell.totalDur
			for i := range analysis.Sections {
				analysis.Sections[i].StartLine = 0
				analysis.Sections[i].EndLine = len(lines)
			}
		} else if len(groupSections) > 0 {
			analysis.Sections = groupSections
			analysis.TotalDur = groupTotalDur
		}
	}

	// Extract error lines for failed jobs
	if job.State == "failed" || job.State == "timed_out" {
		analysis.ErrorLines = extractErrors(lines)
	}

	return analysis
}

// testEntry tracks state during pytest parsing.
type testEntry struct {
	name    string
	startTs time.Time
	endTs   time.Time
	state   string
	lines   int
}

type testParseResult struct {
	sections []LogSection
	totalDur time.Duration
}

// parseTestResults extracts individual test results from pytest output.
// Uses the job's StartedAt as timeline origin and FinishedAt for total duration.
func parseTestResults(lines []string, job buildkite.Job) *testParseResult {
	var entries []testEntry
	var current *testEntry

	for _, rawLine := range lines {
		ll := ParseLogLine(rawLine)
		ts, content := parseLineTimestamp(ll.Content)

		// Check if this line also contains a trailing PASSED/FAILED/SKIPPED
		// e.g., "path/test.py::test_name[param] PASSED" or "path/test.py::test_name[param] SKIPPED"
		if testName, ok := isInlineTestResult(content); ok {
			// Close current test if any
			if current != nil {
				entries = append(entries, *current)
			}
			state := "skipped"
			if strings.HasSuffix(content, " PASSED") {
				state = "passed"
			} else if strings.HasSuffix(content, " FAILED") {
				state = "failed"
			}
			entries = append(entries, testEntry{
				name:    testName,
				startTs: ts,
				endTs:   ts,
				state:   state,
			})
			current = nil
			continue
		}

		// Check for test start
		if testName, ok := isTestStartLine(content); ok {
			// Close previous test
			if current != nil {
				entries = append(entries, *current)
			}
			current = &testEntry{
				name:    testName,
				startTs: ts,
			}
			continue
		}

		// Check for standalone result line
		if state, ok := isTestResultLine(content); ok && current != nil {
			current.state = state
			if !ts.IsZero() {
				current.endTs = ts
			}
			entries = append(entries, *current)
			current = nil
			continue
		}

		// Count lines for current test
		if current != nil {
			current.lines++
		}
	}
	// Close unclosed test
	if current != nil {
		entries = append(entries, *current)
	}

	if len(entries) == 0 {
		return nil
	}

	// Use job's StartedAt as origin for the timeline, falling back to first test
	var origin time.Time
	if job.StartedAt != nil {
		origin = job.StartedAt.Time
	} else {
		origin = entries[0].startTs
	}

	// Total duration: use job's wall-clock time (StartedAt -> FinishedAt or now)
	var totalDur time.Duration
	if job.StartedAt != nil {
		if job.FinishedAt != nil {
			totalDur = job.FinishedAt.Time.Sub(job.StartedAt.Time)
		} else {
			totalDur = time.Since(job.StartedAt.Time)
		}
	}

	var sections []LogSection
	for _, e := range entries {
		var start time.Duration
		var dur time.Duration
		if !e.startTs.IsZero() && !origin.IsZero() {
			start = e.startTs.Sub(origin)
			if start < 0 {
				start = 0
			}
		}
		if !e.startTs.IsZero() && !e.endTs.IsZero() && e.endTs.After(e.startTs) {
			dur = e.endTs.Sub(e.startTs)
		}
		sections = append(sections, LogSection{
			Name:     e.name,
			State:    e.state,
			Start:    start,
			Duration: dur,
			Lines:    e.lines,
		})
	}

	// If we couldn't get job duration, fall back to span of entries
	if totalDur == 0 {
		for _, s := range sections {
			end := s.Start + s.Duration
			if end > totalDur {
				totalDur = end
			}
		}
	}

	return &testParseResult{sections: sections, totalDur: totalDur}
}

// isInlineTestResult checks for lines like:
//
//	path/test.py::test_name[param] PASSED
//	path/test.py::test_name[param] SKIPPED
func isInlineTestResult(content string) (testName string, ok bool) {
	for _, suffix := range []string{" PASSED", " FAILED", " SKIPPED"} {
		if strings.HasSuffix(content, suffix) {
			line := content[:len(content)-len(suffix)]
			if name, ok := isTestStartLine(line + " "); ok {
				return name, true
			}
		}
	}
	return "", false
}

// parseGroupSections extracts sections from group markers (~~~/---/+++) with HeaderTimes.
// Falls back to OSC timestamps embedded in log lines when HeaderTimes is empty.
func parseGroupSections(lines []string, headerTimes []int64, job buildkite.Job) ([]LogSection, time.Duration) {
	type sectionInfo struct {
		name      string
		lines     int
		oscTime   time.Time // OSC timestamp from the group marker line
		lastTs    time.Time // last OSC timestamp seen in this section
		startLine int       // line index of the group marker
		endLine   int       // exclusive end line index
	}
	var sections []sectionInfo
	currentLines := 0
	inSection := false

	for lineIdx, rawLine := range lines {
		ll := ParseLogLine(rawLine)

		if ll.IsGroup {
			// Update last timestamp of previous section
			if inSection {
				sections[len(sections)-1].lines = currentLines
				sections[len(sections)-1].endLine = lineIdx
				if !ll.Timestamp.IsZero() {
					sections[len(sections)-1].lastTs = ll.Timestamp
				}
			}
			name := StripANSI(ll.Content)
			if len(name) >= 4 {
				name = name[4:]
			}
			sections = append(sections, sectionInfo{
				name:      strings.TrimSpace(name),
				oscTime:   ll.Timestamp,
				startLine: lineIdx,
			})
			currentLines = 0
			inSection = true
			continue
		}

		if inSection {
			currentLines++
			if !ll.Timestamp.IsZero() {
				sections[len(sections)-1].lastTs = ll.Timestamp
			}
		}
	}
	if inSection && len(sections) > 0 {
		sections[len(sections)-1].lines = currentLines
		sections[len(sections)-1].endLine = len(lines)
	}

	// Determine timing source: prefer HeaderTimes, fall back to OSC timestamps
	useOSC := len(headerTimes) == 0

	var originNs int64
	if !useOSC {
		originNs = headerTimes[0]
	} else if len(sections) > 0 && !sections[0].oscTime.IsZero() {
		originNs = sections[0].oscTime.UnixNano()
	}

	var result []LogSection
	var totalDur time.Duration
	for i, s := range sections {
		var start time.Duration
		var dur time.Duration

		if !useOSC && i < len(headerTimes) {
			// Use HeaderTimes
			startNs := headerTimes[i]
			start = time.Duration(startNs - originNs)
			var endNs int64
			if i+1 < len(headerTimes) {
				endNs = headerTimes[i+1]
			} else if job.FinishedAt != nil {
				endNs = job.FinishedAt.Time.UnixNano()
			} else {
				endNs = time.Now().UnixNano()
			}
			if endNs > startNs {
				dur = time.Duration(endNs - startNs)
			}
		} else if useOSC && !s.oscTime.IsZero() {
			// Use OSC timestamps
			start = time.Duration(s.oscTime.UnixNano() - originNs)
			if start < 0 {
				start = 0
			}
			// End time: next section's start, or job FinishedAt, or last timestamp in section
			if i+1 < len(sections) && !sections[i+1].oscTime.IsZero() {
				dur = sections[i+1].oscTime.Sub(s.oscTime)
			} else if !s.lastTs.IsZero() && s.lastTs.After(s.oscTime) {
				dur = s.lastTs.Sub(s.oscTime)
			} else if job.FinishedAt != nil {
				dur = job.FinishedAt.Time.Sub(s.oscTime)
			} else {
				dur = time.Since(s.oscTime)
			}
		}

		result = append(result, LogSection{
			Name:      s.name,
			Start:     start,
			Duration:  dur,
			Lines:     s.lines,
			StartLine: s.startLine,
			EndLine:   s.endLine,
		})
		end := start + dur
		if end > totalDur {
			totalDur = end
		}
	}
	return result, totalDur
}

// hasSufficientTiming returns true if the parsed sections provide a meaningful
// timing breakdown. Checks two criteria:
//  1. At least half the sections must have non-zero duration.
//  2. The sum of timed durations must cover at least half of totalDur.
//
// This prevents cases where a few timed tests pass the count threshold but
// don't account for the actual job duration.
func hasSufficientTiming(sections []LogSection, totalDur time.Duration) bool {
	if len(sections) == 0 {
		return false
	}
	timed := 0
	var timedSum time.Duration
	for _, s := range sections {
		if s.Duration > 0 {
			timed++
			timedSum += s.Duration
		}
	}
	if timed*2 < len(sections) {
		return false
	}
	if totalDur > 0 && timedSum*2 < totalDur {
		return false
	}
	return true
}

// AnalyzeSectionLines tries to parse a subset of log lines (from within a group
// section) using the specialized parsers (pytest, docker, shell). Returns nil
// if no sub-sections are found.
func AnalyzeSectionLines(lines []string, sectionName, jobState string, job buildkite.Job) *LogAnalysis {
	if len(lines) < 2 {
		return nil
	}

	// Try specialized parsers on this section's lines
	if tests := parseTestResults(lines, job); tests != nil && len(tests.sections) >= 2 {
		return &LogAnalysis{
			JobName:  sectionName,
			JobState: jobState,
			Sections: tests.sections,
			TotalDur: tests.totalDur,
		}
	}
	if docker := parseDockerBuildSteps(lines, job); docker != nil {
		return &LogAnalysis{
			JobName:  sectionName,
			JobState: jobState,
			Sections: docker.sections,
			TotalDur: docker.totalDur,
		}
	}
	if shell := parseShellCommands(lines, job); shell != nil {
		return &LogAnalysis{
			JobName:  sectionName,
			JobState: jobState,
			Sections: shell.sections,
			TotalDur: shell.totalDur,
		}
	}
	return nil
}

// extractErrors finds error-relevant lines from the log.
func extractErrors(lines []string) []string {
	var errors []string
	seen := make(map[string]bool)

	errorPatterns := []string{"FAIL", "FAILED", "Error:", "ERROR", "panic:", "Traceback", "error:", "Exit status:"}

	for _, rawLine := range lines {
		ll := ParseLogLine(rawLine)
		stripped := strings.TrimSpace(StripANSI(ll.Content))
		if stripped == "" {
			continue
		}
		for _, pat := range errorPatterns {
			if strings.Contains(stripped, pat) && !seen[stripped] {
				seen[stripped] = true
				errors = append(errors, stripped)
				break
			}
		}
	}

	if len(errors) == 0 {
		errors = lastNonEmptyLines(lines, 10)
	}

	return errors
}

// lastNonEmptyLines returns the last n non-empty content lines from the log,
// stopping before any "exit hooks" section.
func lastNonEmptyLines(lines []string, n int) []string {
	var candidates []string
	for _, rawLine := range lines {
		ll := ParseLogLine(rawLine)
		stripped := strings.TrimSpace(StripANSI(ll.Content))
		if stripped == "" {
			continue
		}
		if ll.IsGroup && (strings.Contains(stripped, "exit hooks") || strings.Contains(stripped, "Exit hooks")) {
			break
		}
		candidates = append(candidates, stripped)
	}

	if len(candidates) > n {
		candidates = candidates[len(candidates)-n:]
	}
	return candidates
}
