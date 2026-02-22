package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"

	"github.com/sahilm/fuzzy"

	"github.com/amrmahdi/bkslow/internal/logparse"
	"github.com/amrmahdi/bkslow/internal/render"
)

type jobDetailKeyMap struct {
	Up        key.Binding
	Down      key.Binding
	PageUp    key.Binding
	PageDown  key.Binding
	Home      key.Binding
	End       key.Binding
	Enter     key.Binding
	Search    key.Binding
	NextMatch key.Binding
	PrevMatch key.Binding
	Back      key.Binding
	Quit      key.Binding
}

var jobDetailKeys = jobDetailKeyMap{
	Up:        key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("up/k", "up")),
	Down:      key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("down/j", "down")),
	PageUp:    key.NewBinding(key.WithKeys("pgup", "b"), key.WithHelp("pgup/b", "page up")),
	PageDown:  key.NewBinding(key.WithKeys("pgdown", "f", " "), key.WithHelp("pgdn/f", "page down")),
	Home:      key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("home/g", "top")),
	End:       key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("end/G", "bottom")),
	Enter:     key.NewBinding(key.WithKeys("enter", "right", "l"), key.WithHelp("enter/→", "view log")),
	Search:    key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
	NextMatch: key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next match")),
	PrevMatch: key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "prev match")),
	Back:      key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
	Quit:      key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
}

type jobDetailModel struct {
	jobName     string
	jobState    string
	analysis    *logparse.LogAnalysis
	cursor      int
	offset      int
	width       int
	height      int  // available rows for the section list
	noTiming    bool // true when all sections have zero duration
	searching     bool
	searchInput   string
	searchQuery   string
	filtered      []int // indices into analysis.Sections; nil = show all
	savedCursor   int
	savedOffset   int
	savedQuery    string
	savedFiltered []int
}

func newJobDetail(analysis *logparse.LogAnalysis) jobDetailModel {
	// Filter out sections with empty names
	var filtered []logparse.LogSection
	for _, s := range analysis.Sections {
		if s.Name != "" {
			filtered = append(filtered, s)
		}
	}
	analysis.Sections = filtered

	// Detect if all sections lack timing data
	noTiming := true
	for _, s := range analysis.Sections {
		if s.Duration > 0 {
			noTiming = false
			break
		}
	}

	return jobDetailModel{
		jobName:  analysis.JobName,
		jobState: analysis.JobState,
		analysis: analysis,
		noTiming: noTiming,
	}
}

func (m jobDetailModel) IsSearching() bool {
	return m.searching
}

func (m jobDetailModel) HasActiveFilter() bool {
	return m.filtered != nil
}

// itemCount returns the number of visible items (filtered or all).
func (m jobDetailModel) itemCount() int {
	if m.filtered != nil {
		return len(m.filtered)
	}
	return len(m.analysis.Sections)
}

// realIndex maps a visible index to the real index in analysis.Sections.
func (m jobDetailModel) realIndex(i int) int {
	if m.filtered != nil {
		return m.filtered[i]
	}
	return i
}

func (m jobDetailModel) setSize(w, h int) jobDetailModel {
	m.width = w
	if m.analysis == nil {
		m.height = h - 3
		if m.height < 1 {
			m.height = 1
		}
		return m
	}
	// Reserve lines: header, separator, error panel (up to 7), key hints
	errorLines := 0
	if len(m.analysis.ErrorLines) > 0 {
		errorLines = min(len(m.analysis.ErrorLines), 5) + 1 // +1 for "Errors:" label
	}
	exitLine := 0
	if m.analysis.ExitStatus != nil {
		exitLine = 1
	}
	m.height = h - 3 - errorLines - exitLine
	if m.height < 1 {
		m.height = 1
	}
	m.clampCursor()
	return m
}

func (m *jobDetailModel) clampCursor() {
	n := m.itemCount()
	if n == 0 {
		m.cursor = 0
		m.offset = 0
		return
	}
	if m.cursor >= n {
		m.cursor = n - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.height {
		m.offset = m.cursor - m.height + 1
	}
}

func (m jobDetailModel) selectedSection() *logparse.LogSection {
	if m.itemCount() == 0 {
		return nil
	}
	return &m.analysis.Sections[m.realIndex(m.cursor)]
}

func (m *jobDetailModel) saveSearchState() {
	m.savedCursor = m.cursor
	m.savedOffset = m.offset
	m.savedQuery = m.searchQuery
	m.savedFiltered = m.filtered
}

func (m *jobDetailModel) restoreSearchState() {
	m.searching = false
	m.searchInput = ""
	m.searchQuery = m.savedQuery
	m.filtered = m.savedFiltered
	m.cursor = m.savedCursor
	m.offset = m.savedOffset
	m.clampCursor()
}

func (m *jobDetailModel) applyFilter() {
	if m.searchQuery == "" {
		m.filtered = nil
		return
	}
	names := make([]string, len(m.analysis.Sections))
	for i, s := range m.analysis.Sections {
		names[i] = s.Name
	}
	matches := fuzzy.Find(m.searchQuery, names)
	m.filtered = make([]int, len(matches))
	for i, match := range matches {
		m.filtered[i] = match.Index
	}
	m.cursor = 0
	m.offset = 0
}

func (m *jobDetailModel) clearFilter() {
	realIdx := 0
	if m.filtered != nil && len(m.filtered) > 0 && m.cursor < len(m.filtered) {
		realIdx = m.filtered[m.cursor]
	}
	m.filtered = nil
	m.searchQuery = ""
	m.cursor = realIdx
	m.offset = 0
	m.clampCursor()
}

func (m jobDetailModel) Update(msg tea.Msg) (jobDetailModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if m.itemCount() == 0 && !m.searching {
			if key.Matches(msg, jobDetailKeys.Search) {
				m.saveSearchState()
				m.searching = true
				m.searchInput = ""
				return m, nil
			}
			if key.Matches(msg, key.NewBinding(key.WithKeys("esc"))) && m.filtered != nil {
				m.clearFilter()
				return m, nil
			}
			return m, nil
		}

		// Search mode input handling — filter live as you type
		// Navigation keys (up/down/etc) fall through to the normal handler below
		if m.searching {
			switch {
			case key.Matches(msg, key.NewBinding(key.WithKeys("enter"))):
				m.searching = false
				if m.searchInput == "" {
					m.clearFilter()
				}
				return m, nil
			case key.Matches(msg, key.NewBinding(key.WithKeys("esc"))):
				m.restoreSearchState()
				return m, nil
			case key.Matches(msg, key.NewBinding(key.WithKeys("backspace"))):
				if len(m.searchInput) > 0 {
					_, size := utf8.DecodeLastRuneInString(m.searchInput)
					m.searchInput = m.searchInput[:len(m.searchInput)-size]
				}
				m.searchQuery = m.searchInput
				m.applyFilter()
				return m, nil
			default:
				// Arrow/pgup/pgdn/home/end fall through to navigation below
				navKeys := key.NewBinding(key.WithKeys("up", "down", "pgup", "pgdown", "home", "end"))
				if key.Matches(msg, navKeys) {
					break
				}
				if msg.Text != "" {
					m.searchInput += msg.Text
					m.searchQuery = m.searchInput
					m.applyFilter()
				}
				return m, nil
			}
		}

		n := m.itemCount()
		switch {
		case key.Matches(msg, key.NewBinding(key.WithKeys("esc"))):
			if m.filtered != nil {
				m.clearFilter()
				return m, nil
			}
		case key.Matches(msg, jobDetailKeys.Up):
			if m.cursor > 0 {
				m.cursor--
				if m.cursor < m.offset {
					m.offset = m.cursor
				}
			}
		case key.Matches(msg, jobDetailKeys.Down):
			if m.cursor < n-1 {
				m.cursor++
				if m.cursor >= m.offset+m.height {
					m.offset = m.cursor - m.height + 1
				}
			}
		case key.Matches(msg, jobDetailKeys.PageUp):
			m.cursor -= m.height - 1
			if m.cursor < 0 {
				m.cursor = 0
			}
			if m.cursor < m.offset {
				m.offset = m.cursor
			}
		case key.Matches(msg, jobDetailKeys.PageDown):
			m.cursor += m.height - 1
			if m.cursor >= n {
				m.cursor = n - 1
			}
			if m.cursor >= m.offset+m.height {
				m.offset = m.cursor - m.height + 1
			}
		case key.Matches(msg, jobDetailKeys.Home):
			m.cursor = 0
			m.offset = 0
		case key.Matches(msg, jobDetailKeys.End):
			m.cursor = n - 1
			if m.cursor >= m.offset+m.height {
				m.offset = m.cursor - m.height + 1
			}
		case key.Matches(msg, jobDetailKeys.Search):
			m.saveSearchState()
			m.searching = true
			m.searchInput = ""
			return m, nil
		case key.Matches(msg, jobDetailKeys.NextMatch):
			if m.filtered != nil && n > 0 {
				m.cursor = (m.cursor + 1) % n
				m.clampCursor()
			}
		case key.Matches(msg, jobDetailKeys.PrevMatch):
			if m.filtered != nil && n > 0 {
				m.cursor = (m.cursor - 1 + n) % n
				m.clampCursor()
			}
		}
	}
	return m, nil
}

func (m jobDetailModel) View() string {
	var buf strings.Builder

	// Header
	stateStyle := lipgloss.NewStyle().Foreground(StateColorLG(m.jobState))
	header := fmt.Sprintf("%s (%s) - %s",
		m.jobName, stateStyle.Render(m.jobState), render.FormatDuration(m.analysis.TotalDur))
	buf.WriteString(breadcrumbStyle.Render(header))
	buf.WriteString("\n")

	// Separator
	buf.WriteString(strings.Repeat("\u2500", m.width))
	buf.WriteString("\n")

	if len(m.analysis.Sections) == 0 {
		buf.WriteString("No sections to display.\n")
		return buf.String()
	}

	n := m.itemCount()

	// Layout widths (computed from all sections, not just filtered)
	nameColWidth := 30
	for _, s := range m.analysis.Sections {
		if l := len(s.Name); l > nameColWidth {
			nameColWidth = l
		}
	}

	if n == 0 && m.filtered != nil {
		buf.WriteString(keyHintStyle.Render(fmt.Sprintf("  No matches for %q", m.searchQuery)))
		buf.WriteString("\n")
		for i := 1; i < m.height; i++ {
			buf.WriteString("\n")
		}
	} else {
		// Visible sections
		end := m.offset + m.height
		if end > n {
			end = n
		}

		if m.noTiming {
			// No timing data: show test/section list with state labels only
			stateLabelWidth := 8
			maxNameWidth := m.width - 2 - stateLabelWidth - 1
			if maxNameWidth < 20 {
				maxNameWidth = 20
			}
			if nameColWidth > maxNameWidth {
				nameColWidth = maxNameWidth
			}

			for vi := m.offset; vi < end; vi++ {
				ri := m.realIndex(vi)
				s := m.analysis.Sections[ri]

				cursor := "  "
				if vi == m.cursor {
					cursor = "> "
				}

				name := s.Name
				if len(name) > nameColWidth {
					name = name[:nameColWidth-1] + "\u2026"
				}

				stateLabel := stateTagForSection(s)

				if vi == m.cursor {
					nameStr := selectedStyle.Render(fmt.Sprintf("%-*s", nameColWidth, name))
					buf.WriteString(fmt.Sprintf("%s%s %s", cursor, nameStr, stateLabel))
				} else {
					buf.WriteString(fmt.Sprintf("%s%-*s %s", cursor, nameColWidth, name, stateLabel))
				}
				buf.WriteString("\n")
			}
		} else {
			// Timing data available: show bars and durations
			maxNameWidth := m.width * 35 / 100
			if maxNameWidth < 20 {
				maxNameWidth = 20
			}
			if nameColWidth > maxNameWidth {
				nameColWidth = maxNameWidth
			}

			durColWidth := 8
			for _, s := range m.analysis.Sections {
				if d := len(render.FormatDuration(s.Duration)); d > durColWidth {
					durColWidth = d
				}
			}

			chartWidth := m.width - 2 - nameColWidth - 1 - durColWidth - 1
			chartWidth -= 6 // state label
			if chartWidth < 10 {
				chartWidth = 10
			}

			for vi := m.offset; vi < end; vi++ {
				ri := m.realIndex(vi)
				s := m.analysis.Sections[ri]

				cursor := "  "
				if vi == m.cursor {
					cursor = "> "
				}

				name := s.Name
				if len(name) > nameColWidth {
					name = name[:nameColWidth-1] + "\u2026"
				}

				bar := renderSectionTUIBar(s, m.analysis.TotalDur, chartWidth, m.jobState)
				dur := render.FormatDuration(s.Duration)

				stateLabel := "      "
				if s.State == "failed" {
					failStyle := lipgloss.NewStyle().Foreground(lipgloss.Red)
					stateLabel = failStyle.Render(" FAIL ")
				} else if s.State == "skipped" {
					skipStyle := lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
					stateLabel = skipStyle.Render(" SKIP ")
				}

				if vi == m.cursor {
					nameStr := selectedStyle.Render(fmt.Sprintf("%-*s", nameColWidth, name))
					buf.WriteString(fmt.Sprintf("%s%s %s%s %*s", cursor, nameStr, bar, stateLabel, durColWidth, dur))
				} else {
					buf.WriteString(fmt.Sprintf("%s%-*s %s%s %*s", cursor, nameColWidth, name, bar, stateLabel, durColWidth, dur))
				}
				buf.WriteString("\n")
			}
		}

		// Pad remaining list rows
		for i := end - m.offset; i < m.height; i++ {
			buf.WriteString("\n")
		}
	}

	// Error panel for failed jobs
	if len(m.analysis.ErrorLines) > 0 {
		errHeader := errorStyle.Render("Errors:")
		buf.WriteString(errHeader)
		buf.WriteString("\n")
		showLines := m.analysis.ErrorLines
		if len(showLines) > 5 {
			showLines = showLines[:5]
		}
		for _, line := range showLines {
			if m.width > 7 && len(line) > m.width-4 {
				line = line[:m.width-7] + "..."
			}
			buf.WriteString(errorStyle.Render("  " + line))
			buf.WriteString("\n")
		}
	}

	// Exit status
	if m.analysis.ExitStatus != nil {
		exitColor := lipgloss.Green
		if *m.analysis.ExitStatus != 0 {
			exitColor = lipgloss.Red
		}
		exitStyle := lipgloss.NewStyle().Foreground(exitColor)
		buf.WriteString(exitStyle.Render(fmt.Sprintf("  Exit status: %d", *m.analysis.ExitStatus)))
		buf.WriteString("\n")
	}

	// Key hints or search input
	if m.searching {
		buf.WriteString(searchInputStyle.Render("/" + m.searchInput + "█"))
	} else if m.filtered != nil {
		hints := fmt.Sprintf("filter: %q (%d/%d) | n/N: cycle | esc: clear | enter: view log | q: quit",
			m.searchQuery, len(m.filtered), len(m.analysis.Sections))
		buf.WriteString(keyHintStyle.Render(hints))
	} else {
		buf.WriteString(keyHintStyle.Render("j/k: navigate | pgup/pgdn: page | /: filter | enter: view log | esc: back | q: quit"))
	}

	return buf.String()
}

func stateTagForSection(s logparse.LogSection) string {
	switch s.State {
	case "passed":
		return lipgloss.NewStyle().Foreground(lipgloss.Green).Render("PASS")
	case "failed":
		return lipgloss.NewStyle().Foreground(lipgloss.Red).Render("FAIL")
	case "skipped":
		return lipgloss.NewStyle().Foreground(lipgloss.BrightBlack).Render("SKIP")
	default:
		return ""
	}
}

func renderSectionTUIBar(s logparse.LogSection, totalDur time.Duration, chartWidth int, jobState string) string {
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

	if s.Duration > 0 && endPos <= startPos {
		endPos = startPos + 1
		if endPos > chartWidth {
			endPos = chartWidth
			startPos = chartWidth - 1
		}
	}

	var result strings.Builder

	if startPos > 0 {
		result.WriteString(strings.Repeat(" ", startPos))
	}

	barLen := endPos - startPos
	if barLen > 0 {
		barColor := StateColorLG(jobState)
		if s.State != "" {
			barColor = StateColorLG(s.State)
		}
		barStyle := lipgloss.NewStyle().Foreground(barColor)
		result.WriteString(barStyle.Render(strings.Repeat("\u2593", barLen)))
	}

	if remaining := chartWidth - endPos; remaining > 0 {
		result.WriteString(strings.Repeat(" ", remaining))
	}

	return result.String()
}
