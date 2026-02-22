package logparse

import (
	"strconv"
	"testing"
	"time"

	"github.com/buildkite/go-buildkite/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "no escape sequences",
			input: "hello world",
			want:  "hello world",
		},
		{
			name:  "CSI color codes",
			input: "\x1b[31mError:\x1b[0m test failed",
			want:  "Error: test failed",
		},
		{
			name:  "bold and color",
			input: "\x1b[1m\x1b[31mFAILED\x1b[0m",
			want:  "FAILED",
		},
		{
			name:  "OSC sequence with BEL",
			input: "\x1b]0;window title\x07rest of line",
			want:  "rest of line",
		},
		{
			name:  "Buildkite APC timestamp",
			input: "\x1b_bk;t=1745322209921\x07actual content",
			want:  "actual content",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "mixed ANSI in content",
			input: "\x1b[32m~~~ Setting up\x1b[0m",
			want:  "~~~ Setting up",
		},
		{
			name:  "OSC with ST terminator",
			input: "\x1b]0;title\x1b\\rest",
			want:  "rest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, StripANSI(tt.input))
		})
	}
}

func TestParseLogLine(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantTime  bool
		wantGroup bool
		wantText  string
	}{
		{
			name:      "plain line",
			input:     "just some output",
			wantTime:  false,
			wantGroup: false,
			wantText:  "just some output",
		},
		{
			name:      "OSC timestamp line",
			input:     "\x1b_bk;t=1745322209921\x07running tests...",
			wantTime:  true,
			wantGroup: false,
			wantText:  "running tests...",
		},
		{
			name:      "group marker tilde",
			input:     "\x1b_bk;t=1745322209921\x07~~~ Setting up build environment",
			wantTime:  true,
			wantGroup: true,
			wantText:  "~~~ Setting up build environment",
		},
		{
			name:      "group marker dash",
			input:     "--- Running command",
			wantTime:  false,
			wantGroup: true,
			wantText:  "--- Running command",
		},
		{
			name:      "group marker plus",
			input:     "+++ Uploading artifacts",
			wantTime:  false,
			wantGroup: true,
			wantText:  "+++ Uploading artifacts",
		},
		{
			name:      "ANSI-wrapped group marker",
			input:     "\x1b_bk;t=1000\x07\x1b[33m~~~ Running tests\x1b[0m",
			wantTime:  true,
			wantGroup: true,
			wantText:  "\x1b[33m~~~ Running tests\x1b[0m",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ll := ParseLogLine(tt.input)
			if tt.wantTime {
				assert.False(t, ll.Timestamp.IsZero(), "expected non-zero timestamp")
			} else {
				assert.True(t, ll.Timestamp.IsZero(), "expected zero timestamp")
			}
			assert.Equal(t, tt.wantGroup, ll.IsGroup)
			assert.Equal(t, tt.wantText, ll.Content)
		})
	}
}

func TestParseLogLine_TimestampValue(t *testing.T) {
	line := "\x1b_bk;t=1745322209921\x07content"
	ll := ParseLogLine(line)

	want := time.Unix(0, 1745322209921*int64(time.Millisecond))
	assert.Equal(t, want, ll.Timestamp)
}

func TestAnalyzeLog_Sections(t *testing.T) {
	content := "~~~ Setting up\n" +
		"installing deps\n" +
		"done\n" +
		"~~~ Running command\n" +
		"test line 1\n" +
		"test line 2\n" +
		"test line 3\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0, int64(2 * time.Second)},
	}

	job := buildkite.Job{
		Name:       "My Job",
		State:      "passed",
		FinishedAt: buildkite.NewTimestamp(time.Unix(0, int64(12*time.Second))),
	}

	analysis := AnalyzeLog(jobLog, job)

	assert.Equal(t, "My Job", analysis.JobName)
	assert.Equal(t, "passed", analysis.JobState)
	require.Len(t, analysis.Sections, 2)

	s0 := analysis.Sections[0]
	assert.Equal(t, "Setting up", s0.Name)
	assert.Equal(t, time.Duration(0), s0.Start)
	assert.Equal(t, 2*time.Second, s0.Duration)
	assert.Equal(t, 2, s0.Lines)

	s1 := analysis.Sections[1]
	assert.Equal(t, "Running command", s1.Name)
	assert.Equal(t, 2*time.Second, s1.Start)
	assert.Equal(t, 10*time.Second, s1.Duration)

	assert.Equal(t, 12*time.Second, analysis.TotalDur)
}

func TestAnalyzeLog_ErrorExtraction(t *testing.T) {
	content := "~~~ Running command\n" +
		"running tests...\n" +
		"FAILED tests/test_foo.py::test_bar\n" +
		"Error: assertion failed\n" +
		"~~~ Running exit hooks\n" +
		"cleanup\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0, int64(4 * time.Second)},
	}

	exitCode := 1
	job := buildkite.Job{
		Name:       "Test Job",
		State:      "failed",
		ExitStatus: &exitCode,
	}

	analysis := AnalyzeLog(jobLog, job)

	require.NotEmpty(t, analysis.ErrorLines)
	assert.Contains(t, analysis.ErrorLines, "FAILED tests/test_foo.py::test_bar")
	assert.Contains(t, analysis.ErrorLines, "Error: assertion failed")
	require.NotNil(t, analysis.ExitStatus)
	assert.Equal(t, 1, *analysis.ExitStatus)
}

func TestAnalyzeLog_NoSections(t *testing.T) {
	jobLog := buildkite.JobLog{Content: "line 1\nline 2\nline 3\n"}
	job := buildkite.Job{Name: "Simple", State: "passed"}

	analysis := AnalyzeLog(jobLog, job)
	assert.Empty(t, analysis.Sections)
}

func TestAnalyzeLog_PytestResults(t *testing.T) {
	// Group sections always take priority when there are >= 2.
	// Pytest parsing happens when drilling into a group section.
	content := "~~~ Running command\n" +
		"[2026-02-17T07:10:00Z] $ pytest ...\n" +
		"[2026-02-17T07:10:02Z] tests/test_foo.py::test_bar[case0] INFO starting\n" +
		"[2026-02-17T07:10:02Z] some output\n" +
		"[2026-02-17T07:10:12Z] PASSED\n" +
		"[2026-02-17T07:10:12Z] tests/test_foo.py::test_bar[case1] INFO starting\n" +
		"[2026-02-17T07:10:12Z] more output\n" +
		"[2026-02-17T07:10:22Z] PASSED\n" +
		"[2026-02-17T07:10:22Z] tests/test_foo.py::test_baz[case2] SKIPPED\n" +
		"~~~ Running exit hooks\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0, int64(1 * time.Second), int64(30 * time.Second)},
	}

	job := buildkite.Job{Name: "Test Job", State: "passed"}
	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 2, "should show group sections as top level")

	assert.Equal(t, "Running command", analysis.Sections[0].Name)
	assert.Equal(t, time.Duration(0), analysis.Sections[0].Start)
	assert.Equal(t, 1*time.Second, analysis.Sections[0].Duration)

	assert.Equal(t, "Running exit hooks", analysis.Sections[1].Name)
	assert.Equal(t, 1*time.Second, analysis.Sections[1].Start)
	assert.Equal(t, 29*time.Second, analysis.Sections[1].Duration)
}

func TestAnalyzeLog_PytestFallback_SingleGroup(t *testing.T) {
	// When there's only 1 group section, fall through to pytest parser.
	content := "~~~ Running command\n" +
		"[2026-02-17T07:10:00Z] $ pytest ...\n" +
		"[2026-02-17T07:10:02Z] tests/test_foo.py::test_bar[case0] INFO starting\n" +
		"[2026-02-17T07:10:02Z] some output\n" +
		"[2026-02-17T07:10:12Z] PASSED\n" +
		"[2026-02-17T07:10:12Z] tests/test_foo.py::test_bar[case1] INFO starting\n" +
		"[2026-02-17T07:10:12Z] more output\n" +
		"[2026-02-17T07:10:22Z] PASSED\n" +
		"[2026-02-17T07:10:22Z] tests/test_foo.py::test_baz[case2] SKIPPED\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0},
	}

	job := buildkite.Job{Name: "Test Job", State: "passed"}
	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 3, "should detect pytest tests when only 1 group section")

	assert.Equal(t, "test_foo.py::test_bar[case0]", analysis.Sections[0].Name)
	assert.Equal(t, "passed", analysis.Sections[0].State)
	assert.Equal(t, 10*time.Second, analysis.Sections[0].Duration)

	assert.Equal(t, "test_foo.py::test_bar[case1]", analysis.Sections[1].Name)
	assert.Equal(t, 10*time.Second, analysis.Sections[1].Start)

	assert.Equal(t, "test_foo.py::test_baz[case2]", analysis.Sections[2].Name)
	assert.Equal(t, "skipped", analysis.Sections[2].State)
}

func TestIsDockerStepStart(t *testing.T) {
	tests := []struct {
		input    string
		wantNum  string
		wantName string
		wantOK   bool
	}{
		{"#5 [base 2/7] RUN apt-get update", "5", "[base 2/7] RUN apt-get update", true},
		{"#12 [build_vllm 1/1] RUN cd vllm && pip install", "12", "[build_vllm 1/1] RUN cd vllm && pip install", true},
		{"#3 [stage-1 1/3] FROM ubuntu:22.04", "3", "[stage-1 1/3] FROM ubuntu:22.04", true},
		{"#39 exporting to image", "39", "exporting to image", true},
		{"#1 [internal] load build definition from Dockerfile", "1", "[internal] load build definition from Dockerfile", true},
		{"not a docker line", "", "", false},
		{"#5 42.3 some output", "", "", false},
		{"#5 DONE 42.9s", "", "", false},
		{"#7 CACHED", "", "", false},
		{"#7 ...", "", "", false},
	}
	for _, tt := range tests {
		num, name, ok := isDockerStepStart(tt.input)
		assert.Equal(t, tt.wantOK, ok, "input: %q", tt.input)
		if ok {
			assert.Equal(t, tt.wantNum, num, "input: %q", tt.input)
			assert.Equal(t, tt.wantName, name, "input: %q", tt.input)
		}
	}
}

func TestIsDockerStepDone(t *testing.T) {
	tests := []struct {
		input   string
		wantNum string
		wantDur float64
		wantOK  bool
	}{
		{"#5 DONE 42.9s", "5", 42.9, true},
		{"#12 DONE 687.7s", "12", 687.7, true},
		{"#3 DONE 0.1s", "3", 0.1, true},
		{"#7 DONE 100s", "7", 100.0, true},
		{"not a done line", "", 0, false},
		{"#5 [base 2/7] RUN apt-get update", "", 0, false},
	}
	for _, tt := range tests {
		num, dur, ok := isDockerStepDone(tt.input)
		assert.Equal(t, tt.wantOK, ok, "input: %q", tt.input)
		if ok {
			assert.Equal(t, tt.wantNum, num, "input: %q", tt.input)
			assert.Equal(t, tt.wantDur, dur, "input: %q", tt.input)
		}
	}
}

func TestAnalyzeLog_DockerBuildSteps(t *testing.T) {
	baseMs := int64(1000000)
	oscLine := func(ms int64, content string) string {
		return "\x1b_bk;t=" + strconv.FormatInt(ms, 10) + "\x07" + content
	}

	// Step #3: [base 2/7] RUN apt-get update, DONE 10.0s, finishes at baseMs+15000
	// Step #5: [build 1/3] RUN make, DONE 20.0s, finishes at baseMs+25000
	// Step #7: [test 1/2] RUN pytest, DONE 5.5s, finishes at baseMs+30000
	// Steps #3 and #5 overlap (parallel docker stages)
	content := oscLine(baseMs, "~~~ Running command") + "\n" +
		oscLine(baseMs+1000, "#3 [base 2/7] RUN apt-get update") + "\n" +
		oscLine(baseMs+2000, "#3 0.5 Reading package lists...") + "\n" +
		oscLine(baseMs+3000, "#5 [build 1/3] RUN make") + "\n" +
		oscLine(baseMs+5000, "#3 5.0 Unpacking...") + "\n" +
		oscLine(baseMs+15000, "#3 DONE 10.0s") + "\n" +
		oscLine(baseMs+20000, "#7 [test 1/2] RUN pytest") + "\n" +
		oscLine(baseMs+25000, "#5 DONE 20.0s") + "\n" +
		oscLine(baseMs+30000, "#7 DONE 5.5s") + "\n"

	startTime := time.Unix(0, baseMs*int64(time.Millisecond))
	finishTime := time.Unix(0, (baseMs+35000)*int64(time.Millisecond))
	jobLog := buildkite.JobLog{Content: content}
	job := buildkite.Job{
		Name:       "Docker Build",
		State:      "passed",
		StartedAt:  buildkite.NewTimestamp(startTime),
		FinishedAt: buildkite.NewTimestamp(finishTime),
	}

	analysis := AnalyzeLog(jobLog, job)

	assert.Equal(t, "Docker Build", analysis.JobName)
	require.Len(t, analysis.Sections, 3)

	// Section 0: step #3 — start = end(15s) - dur(10s) = 5s
	assert.Equal(t, "[base 2/7] RUN apt-get update", analysis.Sections[0].Name)
	assert.Equal(t, 5*time.Second, analysis.Sections[0].Start)
	assert.Equal(t, 10*time.Second, analysis.Sections[0].Duration)

	// Section 1: step #5 — start = end(25s) - dur(20s) = 5s
	assert.Equal(t, "[build 1/3] RUN make", analysis.Sections[1].Name)
	assert.Equal(t, 5*time.Second, analysis.Sections[1].Start)
	assert.Equal(t, 20*time.Second, analysis.Sections[1].Duration)

	// Section 2: step #7 — start = end(30s) - dur(5.5s) = 24.5s
	assert.Equal(t, "[test 1/2] RUN pytest", analysis.Sections[2].Name)
	assert.Equal(t, 24500*time.Millisecond, analysis.Sections[2].Start)
	assert.Equal(t, 5500*time.Millisecond, analysis.Sections[2].Duration)

	assert.Equal(t, 35*time.Second, analysis.TotalDur)
}

func TestAnalyzeLog_DockerBuildSteps_TooFew(t *testing.T) {
	content := "~~~ Running command\n" +
		"#3 [base 1/1] RUN echo hello\n" +
		"#3 DONE 0.1s\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0},
	}
	job := buildkite.Job{Name: "Single Step", State: "passed"}

	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 1, "should fall back to group sections")
	assert.Equal(t, "Running command", analysis.Sections[0].Name)
}

func TestAnalyzeLog_ShellCommands(t *testing.T) {
	baseMs := int64(2000000)
	oscLine := func(ms int64, content string) string {
		return "\x1b_bk;t=" + strconv.FormatInt(ms, 10) + "\x07" + content
	}

	content := oscLine(baseMs, "~~~ Running command") + "\n" +
		oscLine(baseMs+1000, "$ pip install -r requirements.txt") + "\n" +
		oscLine(baseMs+2000, "Collecting package...") + "\n" +
		oscLine(baseMs+10000, "Successfully installed...") + "\n" +
		oscLine(baseMs+11000, "$ python setup.py build") + "\n" +
		oscLine(baseMs+15000, "running build") + "\n" +
		oscLine(baseMs+41000, "$ pytest tests/") + "\n" +
		oscLine(baseMs+42000, "collecting tests...") + "\n" +
		oscLine(baseMs+90000, "10 passed") + "\n"

	startTime := time.Unix(0, baseMs*int64(time.Millisecond))
	finishTime := time.Unix(0, (baseMs+100000)*int64(time.Millisecond))
	jobLog := buildkite.JobLog{Content: content}
	job := buildkite.Job{
		Name:       "Build Job",
		State:      "passed",
		StartedAt:  buildkite.NewTimestamp(startTime),
		FinishedAt: buildkite.NewTimestamp(finishTime),
	}

	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 3)

	// Command 0: pip install, starts at t+1s, duration = 11s-1s = 10s
	assert.Equal(t, "pip install -r requirements.txt", analysis.Sections[0].Name)
	assert.Equal(t, 1*time.Second, analysis.Sections[0].Start)
	assert.Equal(t, 10*time.Second, analysis.Sections[0].Duration)

	// Command 1: python setup.py build, starts at t+11s, duration = 41s-11s = 30s
	assert.Equal(t, "python setup.py build", analysis.Sections[1].Name)
	assert.Equal(t, 11*time.Second, analysis.Sections[1].Start)
	assert.Equal(t, 30*time.Second, analysis.Sections[1].Duration)

	// Command 2: pytest, starts at t+41s, duration = finish(100s) - 41s = 59s
	assert.Equal(t, "pytest tests/", analysis.Sections[2].Name)
	assert.Equal(t, 41*time.Second, analysis.Sections[2].Start)
	assert.Equal(t, 59*time.Second, analysis.Sections[2].Duration)

	assert.Equal(t, 100*time.Second, analysis.TotalDur)
}

func TestAnalyzeLog_ShellCommands_TooFew(t *testing.T) {
	baseMs := int64(3000000)
	oscLine := func(ms int64, content string) string {
		return "\x1b_bk;t=" + strconv.FormatInt(ms, 10) + "\x07" + content
	}

	content := oscLine(baseMs, "~~~ Running command") + "\n" +
		oscLine(baseMs+1000, "$ echo hello") + "\n" +
		oscLine(baseMs+2000, "hello") + "\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0},
	}
	job := buildkite.Job{Name: "Single Cmd", State: "passed"}

	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 1, "should fall back to group sections")
	assert.Equal(t, "Running command", analysis.Sections[0].Name)
}

func TestAnalyzeLog_ShellCommands_NoTimestamps(t *testing.T) {
	content := "~~~ Running command\n" +
		"$ pip install foo\n" +
		"installed\n" +
		"$ pytest\n" +
		"passed\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0},
	}
	job := buildkite.Job{Name: "No TS", State: "passed"}

	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 1, "should fall back to group sections without OSC timestamps")
	assert.Equal(t, "Running command", analysis.Sections[0].Name)
}

func TestAnalyzeLog_PytestZeroDuration_FallsThrough(t *testing.T) {
	// Pytest lines without timestamps produce zero durations.
	// Parser should fall through to group sections which have HeaderTimes.
	content := "~~~ Running command\n" +
		"$ pytest -v\n" +
		"~~~ Running tests\n" +
		"tests/test_foo.py::test_bar PASSED\n" +
		"tests/test_baz.py::test_qux PASSED\n" +
		"~~~ Cleanup\n" +
		"done\n"

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0, int64(5 * time.Second), int64(60 * time.Second), int64(65 * time.Second)},
	}
	job := buildkite.Job{
		Name:       "Test Suite",
		State:      "passed",
		FinishedAt: buildkite.NewTimestamp(time.Unix(0, int64(70*time.Second))),
	}

	analysis := AnalyzeLog(jobLog, job)

	// Should use group sections (3 sections with timing), NOT pytest (2 tests with 0s)
	require.Len(t, analysis.Sections, 3, "should fall through to group sections when pytest has zero durations")
	assert.Equal(t, "Running command", analysis.Sections[0].Name)
	assert.Equal(t, "Running tests", analysis.Sections[1].Name)
	assert.Equal(t, "Cleanup", analysis.Sections[2].Name)
	assert.Equal(t, 55*time.Second, analysis.Sections[1].Duration)
}

func TestAnalyzeLog_GroupSectionsPreferredOverShell(t *testing.T) {
	// When group sections outnumber shell commands, prefer group sections
	// (they match the Buildkite UI).
	baseMs := int64(5000000)
	oscLine := func(ms int64, content string) string {
		return "\x1b_bk;t=" + strconv.FormatInt(ms, 10) + "\x07" + content
	}

	content := oscLine(baseMs, "~~~ Bootstrapping") + "\n" +
		oscLine(baseMs+1000, "$ cd /workspace") + "\n" +
		oscLine(baseMs+1100, "$ git clone repo") + "\n" +
		oscLine(baseMs+30000, "~~~ Running pre-command hook") + "\n" +
		oscLine(baseMs+31000, "$ /hooks/pre-command") + "\n" +
		oscLine(baseMs+60000, "~~~ Running commands") + "\n" +
		oscLine(baseMs+61000, "$ bash run-tests.sh") + "\n" +
		oscLine(baseMs+300000, "~~~ Cleanup") + "\n" +
		oscLine(baseMs+301000, "done") + "\n"

	startTime := time.Unix(0, baseMs*int64(time.Millisecond))
	finishTime := time.Unix(0, (baseMs+310000)*int64(time.Millisecond))
	jobLog := buildkite.JobLog{Content: content}
	job := buildkite.Job{
		Name:       "CI Job",
		State:      "passed",
		StartedAt:  buildkite.NewTimestamp(startTime),
		FinishedAt: buildkite.NewTimestamp(finishTime),
	}

	analysis := AnalyzeLog(jobLog, job)

	// 4 group sections vs 4 shell commands — group sections preferred (equal count)
	require.Len(t, analysis.Sections, 4, "should prefer group sections over shell commands")
	assert.Equal(t, "Bootstrapping", analysis.Sections[0].Name)
	assert.Equal(t, "Running pre-command hook", analysis.Sections[1].Name)
	assert.Equal(t, "Running commands", analysis.Sections[2].Name)
	assert.Equal(t, "Cleanup", analysis.Sections[3].Name)

	// Group sections should have non-zero durations from OSC timestamps
	assert.True(t, analysis.Sections[0].Duration > 0)
	assert.True(t, analysis.Sections[2].Duration > 0)
}

func TestHasSufficientTiming(t *testing.T) {
	assert.False(t, hasSufficientTiming(nil, 0))
	assert.False(t, hasSufficientTiming([]LogSection{{Duration: 0}, {Duration: 0}}, 10*time.Second))

	// 1 of 2 = 50% count, but 1s of 10s = 10% coverage — not sufficient
	assert.False(t, hasSufficientTiming([]LogSection{
		{Duration: 0}, {Duration: time.Second},
	}, 10*time.Second))

	// 1 of 4 = 25% count — not sufficient
	assert.False(t, hasSufficientTiming([]LogSection{
		{Duration: 0}, {Duration: 0}, {Duration: 0}, {Duration: time.Second},
	}, 2*time.Second))

	// 2 of 4 = 50% count, 6s of 10s = 60% coverage — sufficient
	assert.True(t, hasSufficientTiming([]LogSection{
		{Duration: 0}, {Duration: 3 * time.Second}, {Duration: 0}, {Duration: 3 * time.Second},
	}, 10*time.Second))

	// All timed, good coverage — sufficient
	assert.True(t, hasSufficientTiming([]LogSection{
		{Duration: 5 * time.Second}, {Duration: 5 * time.Second},
	}, 10*time.Second))

	// totalDur 0 — skip coverage check, count check passes
	assert.True(t, hasSufficientTiming([]LogSection{
		{Duration: time.Second}, {Duration: time.Second},
	}, 0))
}

func TestAnalyzeLog_GroupSections_LineRanges(t *testing.T) {
	content := "~~~ Setting up\n" + // line 0
		"line A\n" + // line 1
		"line B\n" + // line 2
		"~~~ Running command\n" + // line 3
		"line C\n" + // line 4
		"line D\n" + // line 5
		"line E\n" // line 6

	jobLog := buildkite.JobLog{
		Content:     content,
		HeaderTimes: []int64{0, int64(5 * time.Second)},
	}
	job := buildkite.Job{
		Name:       "Line Range Job",
		State:      "passed",
		FinishedAt: buildkite.NewTimestamp(time.Unix(0, int64(10*time.Second))),
	}

	analysis := AnalyzeLog(jobLog, job)

	require.Len(t, analysis.Sections, 2)
	assert.Equal(t, 0, analysis.Sections[0].StartLine)
	assert.Equal(t, 3, analysis.Sections[0].EndLine)
	assert.Equal(t, 3, analysis.Sections[1].StartLine)
	assert.Equal(t, 8, analysis.Sections[1].EndLine) // 8 because trailing \n creates an empty line
}

func TestAnalyzeLog_LabelFallback(t *testing.T) {
	jobLog := buildkite.JobLog{
		Content:     "~~~ Setup\nline\n",
		HeaderTimes: []int64{0},
	}
	job := buildkite.Job{Label: "My Label", State: "passed"}

	analysis := AnalyzeLog(jobLog, job)
	assert.Equal(t, "My Label", analysis.JobName)
}
