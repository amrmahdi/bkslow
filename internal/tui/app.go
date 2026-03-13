package tui

import (
	"fmt"
	"strings"
	"time"

	gobuildkite "github.com/buildkite/go-buildkite/v4"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"

	"github.com/amrmahdi/bkslow/internal/buildkite"
	"github.com/amrmahdi/bkslow/internal/logparse"
)

// activeView identifies the current TUI screen.
type activeView int

const (
	viewWaterfall activeView = iota
	viewJobDetail
	viewFileGroup // test files grouped by filename
	viewSubDetail // expanded group section (pytest/docker/shell sub-sections)
	viewLog
)

// BuildParams re-exports the type used by the TUI entry point.
type BuildParams = buildkite.BuildParams

// jobCache stores fetched log data for a single job.
type jobCache struct {
	analysis *logparse.LogAnalysis
	lines    []string // raw log lines
}

// Messages for async data fetching.
type buildFetchedMsg struct {
	timeline buildkite.Timeline
	build    gobuildkite.Build
	err      error
}

type jobLogFetchedMsg struct {
	jobID    string
	analysis *logparse.LogAnalysis
	lines    []string
	err      error
}

// model is the root Bubble Tea model.
type model struct {
	// Config
	token  string
	params BuildParams

	// State
	active  activeView
	loading bool
	err     error
	width   int
	height  int

	// Cached data
	build    gobuildkite.Build
	timeline buildkite.Timeline
	cache    map[string]*jobCache

	// Current job context (for drill-down)
	currentJobID      string
	currentSectionIdx int    // selected group section index when entering sub-detail
	subDetailLines    []string // raw lines of the expanded section

	// File group drill-down (pytest file grouping)
	fileGroupSections *logparse.LogAnalysis // full per-test analysis (for filtering by file)

	// Sub-models
	spinner   spinner.Model
	waterfall waterfallModel
	jobDetail jobDetailModel
	fileGroup jobDetailModel // test files grouped by filename
	subDetail jobDetailModel // expanded group section sub-detail
	logView   logViewModel
}

// Run starts the interactive TUI.
func Run(token string, params BuildParams) error {
	m := model{
		token:   token,
		params:  params,
		loading: true,
		active:  viewWaterfall,
		cache:   make(map[string]*jobCache),
		spinner: spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(spinnerStyle)),
	}

	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("TUI error: %w", err)
	}
	return nil
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, fetchBuild(m.token, m.params))
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m = m.resizeSubModels()
		return m, nil

	case tea.KeyPressMsg:
		// When a sub-model is in search mode, delegate all keys to it
		if m.isActiveSearching() {
			return m.updateActiveView(msg)
		}

		// When a sub-model has an active filter and Esc is pressed, let it clear the filter
		if key.Matches(msg, key.NewBinding(key.WithKeys("esc"))) && m.hasActiveFilter() {
			return m.updateActiveView(msg)
		}

		// Global quit
		if key.Matches(msg, key.NewBinding(key.WithKeys("q"))) {
			return m, tea.Quit
		}

		// Handle Esc/Left/h for back navigation
		// In logview, only Esc navigates back (left/h are used for horizontal scroll)
		if key.Matches(msg, key.NewBinding(key.WithKeys("esc", "left", "h"))) {
			switch m.active {
			case viewLog:
				if key.Matches(msg, key.NewBinding(key.WithKeys("esc"))) {
					if m.subDetailLines != nil {
						m.active = viewSubDetail
					} else {
						m.active = viewJobDetail
					}
					return m, nil
				}
			case viewSubDetail:
				m.subDetailLines = nil
				if m.fileGroupSections != nil {
					m.active = viewFileGroup
				} else {
					m.active = viewJobDetail
				}
				return m, nil
			case viewFileGroup:
				m.fileGroupSections = nil
				m.active = viewJobDetail
				return m, nil
			case viewJobDetail:
				m.active = viewWaterfall
				return m, nil
			case viewWaterfall:
				// Only Esc quits from top level, not left/h
				if key.Matches(msg, key.NewBinding(key.WithKeys("esc"))) {
					return m, tea.Quit
				}
			}
		}

		// Handle Enter/Right for drill-down
		if key.Matches(msg, key.NewBinding(key.WithKeys("enter", "right", "l"))) && !m.loading {
			switch m.active {
			case viewWaterfall:
				return m.enterJob()
			case viewJobDetail:
				return m.enterSection()
			case viewFileGroup:
				return m.enterFileGroup()
			case viewSubDetail:
				return m.enterSubSection()
			}
		}

		// Delegate navigation to active sub-model
		if !m.loading {
			return m.updateActiveView(msg)
		}
		return m, nil

	case spinner.TickMsg:
		if m.loading {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
		return m, nil

	case buildFetchedMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.build = msg.build
		m.timeline = msg.timeline
		m.waterfall = newWaterfall(m.timeline)
		m.waterfall = m.waterfall.setSize(m.width, m.height)
		return m, nil

	case jobLogFetchedMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		// Cache the result
		m.cache[msg.jobID] = &jobCache{
			analysis: msg.analysis,
			lines:    msg.lines,
		}
		// Switch to job detail view
		m.currentJobID = msg.jobID
		m.jobDetail = newJobDetail(msg.analysis)
		m.jobDetail = m.jobDetail.setSize(m.width, m.height)
		m.active = viewJobDetail
		return m, nil
	}

	return m, nil
}

func (m model) View() tea.View {
	if m.err != nil {
		v := tea.NewView(errorStyle.Render(fmt.Sprintf("Error: %v\n\nPress q to quit.", m.err)))
		v.AltScreen = true
		return v
	}

	if m.loading {
		s := fmt.Sprintf("\n  %s Loading build #%d...\n", m.spinner.View(), m.params.BuildNumber)
		v := tea.NewView(s)
		v.AltScreen = true
		return v
	}

	var content string
	switch m.active {
	case viewWaterfall:
		content = m.waterfall.View()
	case viewJobDetail:
		content = m.jobDetail.View()
	case viewFileGroup:
		content = m.fileGroup.View()
	case viewSubDetail:
		content = m.subDetail.View()
	case viewLog:
		content = m.logView.View()
	}

	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

func (m model) hasActiveFilter() bool {
	switch m.active {
	case viewWaterfall:
		return m.waterfall.HasActiveFilter()
	case viewJobDetail:
		return m.jobDetail.HasActiveFilter()
	case viewFileGroup:
		return m.fileGroup.HasActiveFilter()
	case viewSubDetail:
		return m.subDetail.HasActiveFilter()
	}
	return false
}

func (m model) isActiveSearching() bool {
	switch m.active {
	case viewWaterfall:
		return m.waterfall.IsSearching()
	case viewJobDetail:
		return m.jobDetail.IsSearching()
	case viewFileGroup:
		return m.fileGroup.IsSearching()
	case viewSubDetail:
		return m.subDetail.IsSearching()
	case viewLog:
		return m.logView.IsSearching()
	}
	return false
}

func (m model) resizeSubModels() model {
	m.waterfall = m.waterfall.setSize(m.width, m.height)
	m.jobDetail = m.jobDetail.setSize(m.width, m.height)
	m.fileGroup = m.fileGroup.setSize(m.width, m.height)
	m.subDetail = m.subDetail.setSize(m.width, m.height)
	m.logView = m.logView.setSize(m.width, m.height)
	return m
}

func (m model) updateActiveView(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.active {
	case viewWaterfall:
		m.waterfall, cmd = m.waterfall.Update(msg)
	case viewJobDetail:
		m.jobDetail, cmd = m.jobDetail.Update(msg)
	case viewFileGroup:
		m.fileGroup, cmd = m.fileGroup.Update(msg)
	case viewSubDetail:
		m.subDetail, cmd = m.subDetail.Update(msg)
	case viewLog:
		m.logView, cmd = m.logView.Update(msg)
	}
	return m, cmd
}

func (m model) enterJob() (tea.Model, tea.Cmd) {
	entry := m.waterfall.selectedEntry()
	if entry == nil || entry.JobID == "" {
		return m, nil
	}

	// Cache hit — switch immediately
	if cached, ok := m.cache[entry.JobID]; ok {
		m.currentJobID = entry.JobID
		m.jobDetail = newJobDetail(cached.analysis)
		m.jobDetail = m.jobDetail.setSize(m.width, m.height)
		m.active = viewJobDetail
		return m, nil
	}

	// Cache miss — fetch job log
	m.loading = true
	return m, tea.Batch(m.spinner.Tick, fetchJobLog(m.token, m.params, m.build, entry.JobID))
}

func (m model) enterSection() (tea.Model, tea.Cmd) {
	section := m.jobDetail.selectedSection()
	if section == nil {
		return m, nil
	}

	cached, ok := m.cache[m.currentJobID]
	if !ok || len(cached.lines) == 0 {
		return m, nil
	}

	// Extract raw lines for the section
	startLine := section.StartLine
	endLine := section.EndLine
	if startLine < 0 {
		startLine = 0
	}
	if endLine > len(cached.lines) {
		endLine = len(cached.lines)
	}
	if startLine >= endLine {
		startLine = 0
		endLine = len(cached.lines)
	}

	rawLines := cached.lines[startLine:endLine]

	// Find the matching job for sub-analysis
	var matchedJob gobuildkite.Job
	for _, j := range m.build.Jobs {
		if j.ID == m.currentJobID {
			matchedJob = j
			break
		}
	}

	// Try to expand the section into sub-sections (pytest, docker, shell)
	subAnalysis := logparse.AnalyzeSectionLines(rawLines, section.Name, m.jobDetail.jobState, matchedJob)
	if subAnalysis != nil && len(subAnalysis.Sections) >= 2 {
		// Try grouping by test file first
		fileAnalysis := groupByTestFile(subAnalysis)
		if fileAnalysis != nil {
			m.subDetailLines = rawLines
			m.fileGroupSections = subAnalysis
			m.fileGroup = newJobDetail(fileAnalysis)
			m.fileGroup = m.fileGroup.setSize(m.width, m.height)
			m.active = viewFileGroup
			return m, nil
		}

		m.subDetailLines = rawLines
		m.fileGroupSections = nil
		m.subDetail = newJobDetail(subAnalysis)
		m.subDetail = m.subDetail.setSize(m.width, m.height)
		m.active = viewSubDetail
		return m, nil
	}

	// Not expandable — show raw log
	m.subDetailLines = nil
	m.fileGroupSections = nil
	m.logView = newLogView(section.Name, rawLines)
	m.logView = m.logView.setSize(m.width, m.height)
	m.active = viewLog
	return m, nil
}

func (m model) enterFileGroup() (tea.Model, tea.Cmd) {
	section := m.fileGroup.selectedSection()
	if section == nil || m.fileGroupSections == nil {
		return m, nil
	}

	// Extract filename from "filename.py (N tests)"
	filename := section.Name
	if idx := strings.Index(filename, " ("); idx != -1 {
		filename = filename[:idx]
	}

	// Filter to tests from this file
	var filtered []logparse.LogSection
	prefix := filename + "::"
	for _, s := range m.fileGroupSections.Sections {
		if strings.HasPrefix(s.Name, prefix) {
			stripped := s
			stripped.Name = strings.TrimPrefix(s.Name, prefix)
			filtered = append(filtered, stripped)
		}
	}

	if len(filtered) == 0 {
		return m, nil
	}

	fileAnalysis := &logparse.LogAnalysis{
		JobName:  filename,
		JobState: m.fileGroupSections.JobState,
		Sections: filtered,
		TotalDur: section.Duration,
	}

	m.subDetail = newJobDetail(fileAnalysis)
	m.subDetail = m.subDetail.setSize(m.width, m.height)
	m.active = viewSubDetail
	return m, nil
}

func (m model) enterSubSection() (tea.Model, tea.Cmd) {
	section := m.subDetail.selectedSection()
	if section == nil {
		return m, nil
	}

	// Show raw log for the sub-section.
	// Sub-sections don't have line ranges into subDetailLines, so show all lines.
	m.logView = newLogView(section.Name, m.subDetailLines)
	m.logView = m.logView.setSize(m.width, m.height)
	m.active = viewLog
	return m, nil
}

// groupByTestFile groups pytest-style sections (name contains "::") by their
// test file name, summing durations. Returns nil if fewer than 2 files found.
func groupByTestFile(analysis *logparse.LogAnalysis) *logparse.LogAnalysis {
	type fileInfo struct {
		name      string
		duration  time.Duration
		start     time.Duration
		end       time.Duration
		count     int
		hasFailed bool
	}

	files := make(map[string]*fileInfo)
	var order []string

	for _, s := range analysis.Sections {
		parts := strings.SplitN(s.Name, "::", 2)
		if len(parts) < 2 {
			continue
		}
		filename := parts[0]

		fi, ok := files[filename]
		if !ok {
			fi = &fileInfo{
				name:  filename,
				start: s.Start,
				end:   s.Start + s.Duration,
			}
			files[filename] = fi
			order = append(order, filename)
		}
		fi.duration += s.Duration
		fi.count++
		if s.Start < fi.start {
			fi.start = s.Start
		}
		if endTime := s.Start + s.Duration; endTime > fi.end {
			fi.end = endTime
		}
		if s.State == "failed" {
			fi.hasFailed = true
		}
	}

	if len(order) < 2 {
		return nil
	}

	var sections []logparse.LogSection
	for _, filename := range order {
		fi := files[filename]
		state := "passed"
		if fi.hasFailed {
			state = "failed"
		}
		sections = append(sections, logparse.LogSection{
			Name:     fmt.Sprintf("%s (%d tests)", filename, fi.count),
			State:    state,
			Start:    fi.start,
			Duration: fi.duration,
		})
	}

	return &logparse.LogAnalysis{
		JobName:  analysis.JobName,
		JobState: analysis.JobState,
		Sections: sections,
		TotalDur: analysis.TotalDur,
	}
}

// fetchBuild returns a command that fetches the build data.
func fetchBuild(token string, params BuildParams) tea.Cmd {
	return func() tea.Msg {
		build, err := buildkite.FetchBuild(token, params)
		if err != nil {
			return buildFetchedMsg{err: err}
		}
		tl := buildkite.BuildTimeline(build, params, "script", "start", false)
		return buildFetchedMsg{timeline: tl, build: build}
	}
}

// fetchJobLog returns a command that fetches and analyzes a job's log.
func fetchJobLog(token string, params BuildParams, build gobuildkite.Build, jobID string) tea.Cmd {
	return func() tea.Msg {
		p := params
		p.JobID = jobID
		jobLog, err := buildkite.FetchJobLog(token, p)
		if err != nil {
			return jobLogFetchedMsg{jobID: jobID, err: err}
		}

		// Find the matching job in the cached build
		var matchedJob gobuildkite.Job
		for _, j := range build.Jobs {
			if j.ID == jobID {
				matchedJob = j
				break
			}
		}

		analysis := logparse.AnalyzeLog(jobLog, matchedJob)
		lines := strings.Split(jobLog.Content, "\n")

		return jobLogFetchedMsg{
			jobID:    jobID,
			analysis: analysis,
			lines:    lines,
		}
	}
}
