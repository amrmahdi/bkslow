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

	"github.com/amrmahdi/bkslow/internal/buildkite"
	"github.com/amrmahdi/bkslow/internal/render"
)

type waterfallKeyMap struct {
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
	Quit      key.Binding
}

var waterfallKeys = waterfallKeyMap{
	Up:        key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("up/k", "up")),
	Down:      key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("down/j", "down")),
	PageUp:    key.NewBinding(key.WithKeys("pgup", "b"), key.WithHelp("pgup/b", "page up")),
	PageDown:  key.NewBinding(key.WithKeys("pgdown", "f", " "), key.WithHelp("pgdn/f", "page down")),
	Home:      key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("home/g", "top")),
	End:       key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("end/G", "bottom")),
	Enter:     key.NewBinding(key.WithKeys("enter", "right", "l"), key.WithHelp("enter/→", "open job")),
	Search:    key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
	NextMatch: key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next match")),
	PrevMatch: key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "prev match")),
	Quit:      key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
}

type waterfallModel struct {
	timeline      buildkite.Timeline
	cursor        int
	offset        int // first visible row index
	width         int
	height        int // available rows for the list
	searching     bool
	searchInput   string
	searchQuery   string
	filtered      []int // indices into timeline.Entries; nil = show all
	savedCursor   int   // cursor before entering search mode
	savedOffset   int   // offset before entering search mode
	savedQuery    string
	savedFiltered []int
}

func newWaterfall(tl buildkite.Timeline) waterfallModel {
	return waterfallModel{timeline: tl}
}

func (m waterfallModel) IsSearching() bool {
	return m.searching
}

func (m waterfallModel) HasActiveFilter() bool {
	return m.filtered != nil
}

// itemCount returns the number of visible items (filtered or all).
func (m waterfallModel) itemCount() int {
	if m.filtered != nil {
		return len(m.filtered)
	}
	return len(m.timeline.Entries)
}

// realIndex maps a visible index to the real index in timeline.Entries.
func (m waterfallModel) realIndex(i int) int {
	if m.filtered != nil {
		return m.filtered[i]
	}
	return i
}

func (m waterfallModel) setSize(w, h int) waterfallModel {
	m.width = w
	// Reserve 3 lines: header, separator, key hints
	m.height = h - 3
	if m.height < 1 {
		m.height = 1
	}
	m.clampCursor()
	return m
}

func (m *waterfallModel) clampCursor() {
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

func (m waterfallModel) selectedEntry() *buildkite.TimelineEntry {
	if m.itemCount() == 0 {
		return nil
	}
	return &m.timeline.Entries[m.realIndex(m.cursor)]
}

func (m *waterfallModel) saveSearchState() {
	m.savedCursor = m.cursor
	m.savedOffset = m.offset
	m.savedQuery = m.searchQuery
	m.savedFiltered = m.filtered
}

func (m *waterfallModel) restoreSearchState() {
	m.searching = false
	m.searchInput = ""
	m.searchQuery = m.savedQuery
	m.filtered = m.savedFiltered
	m.cursor = m.savedCursor
	m.offset = m.savedOffset
	m.clampCursor()
}

func (m *waterfallModel) applyFilter() {
	if m.searchQuery == "" {
		m.filtered = nil
		return
	}
	names := make([]string, len(m.timeline.Entries))
	for i, e := range m.timeline.Entries {
		names[i] = e.Name
	}
	matches := fuzzy.Find(m.searchQuery, names)
	m.filtered = make([]int, len(matches))
	for i, match := range matches {
		m.filtered[i] = match.Index
	}
	m.cursor = 0
	m.offset = 0
}

func (m *waterfallModel) clearFilter() {
	// Try to preserve selection: map current filtered cursor back to real index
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

func (m waterfallModel) Update(msg tea.Msg) (waterfallModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if m.itemCount() == 0 && !m.searching {
			// Allow search even with empty filtered results
			if key.Matches(msg, waterfallKeys.Search) {
				m.saveSearchState()
				m.searching = true
				m.searchInput = ""
				return m, nil
			}
			// Allow Esc to clear filter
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
		case key.Matches(msg, waterfallKeys.Up):
			if m.cursor > 0 {
				m.cursor--
				if m.cursor < m.offset {
					m.offset = m.cursor
				}
			}
		case key.Matches(msg, waterfallKeys.Down):
			if m.cursor < n-1 {
				m.cursor++
				if m.cursor >= m.offset+m.height {
					m.offset = m.cursor - m.height + 1
				}
			}
		case key.Matches(msg, waterfallKeys.PageUp):
			m.cursor -= m.height - 1
			if m.cursor < 0 {
				m.cursor = 0
			}
			if m.cursor < m.offset {
				m.offset = m.cursor
			}
		case key.Matches(msg, waterfallKeys.PageDown):
			m.cursor += m.height - 1
			if m.cursor >= n {
				m.cursor = n - 1
			}
			if m.cursor >= m.offset+m.height {
				m.offset = m.cursor - m.height + 1
			}
		case key.Matches(msg, waterfallKeys.Home):
			m.cursor = 0
			m.offset = 0
		case key.Matches(msg, waterfallKeys.End):
			m.cursor = n - 1
			if m.cursor >= m.offset+m.height {
				m.offset = m.cursor - m.height + 1
			}
		case key.Matches(msg, waterfallKeys.Search):
			m.saveSearchState()
			m.searching = true
			m.searchInput = ""
			return m, nil
		case key.Matches(msg, waterfallKeys.NextMatch):
			if m.filtered != nil && n > 0 {
				m.cursor = (m.cursor + 1) % n
				m.clampCursor()
			}
		case key.Matches(msg, waterfallKeys.PrevMatch):
			if m.filtered != nil && n > 0 {
				m.cursor = (m.cursor - 1 + n) % n
				m.clampCursor()
			}
		}
	}
	return m, nil
}

func (m waterfallModel) View() string {
	if len(m.timeline.Entries) == 0 {
		return "No jobs to display."
	}

	var buf strings.Builder

	// Calculate layout widths from all entries (not just filtered)
	nameColWidth := 30
	for _, e := range m.timeline.Entries {
		if l := len(e.Name); l > nameColWidth {
			nameColWidth = l
		}
	}
	maxNameWidth := m.width * 35 / 100
	if maxNameWidth < 20 {
		maxNameWidth = 20
	}
	if nameColWidth > maxNameWidth {
		nameColWidth = maxNameWidth
	}

	durColWidth := 8
	for _, e := range m.timeline.Entries {
		if d := len(render.FormatDuration(e.TotalDur)); d > durColWidth {
			durColWidth = d
		}
	}

	// Chart width: remaining space after cursor(2) + name + separator(1) + dur
	chartWidth := m.width - 2 - nameColWidth - 1 - durColWidth - 1
	if chartWidth < 10 {
		chartWidth = 10
	}

	// Header
	header := fmt.Sprintf("Build #%d - %s (%s) - %s",
		m.timeline.BuildNumber, m.timeline.OrgPipeline,
		m.timeline.State, render.FormatDuration(m.timeline.TotalDur))
	buf.WriteString(breadcrumbStyle.Render(header))
	buf.WriteString("\n")

	// Separator
	buf.WriteString(strings.Repeat("\u2500", m.width))
	buf.WriteString("\n")

	n := m.itemCount()
	if n == 0 && m.filtered != nil {
		buf.WriteString(keyHintStyle.Render(fmt.Sprintf("  No matches for %q", m.searchQuery)))
		buf.WriteString("\n")
		for i := 1; i < m.height; i++ {
			buf.WriteString("\n")
		}
	} else {
		// Visible entries
		end := m.offset + m.height
		if end > n {
			end = n
		}

		for vi := m.offset; vi < end; vi++ {
			ri := m.realIndex(vi)
			e := m.timeline.Entries[ri]

			// Cursor indicator
			cursor := "  "
			if vi == m.cursor {
				cursor = "> "
			}

			// Name (truncated)
			name := e.Name
			if len(name) > nameColWidth {
				name = name[:nameColWidth-1] + "\u2026"
			}

			// Timing bar
			bar := renderTUIBar(e, m.timeline.TotalDur, chartWidth)

			// Duration
			dur := render.FormatDuration(e.TotalDur)

			if vi == m.cursor {
				nameStr := selectedStyle.Render(fmt.Sprintf("%-*s", nameColWidth, name))
				buf.WriteString(fmt.Sprintf("%s%s %s %*s", cursor, nameStr, bar, durColWidth, dur))
			} else {
				buf.WriteString(fmt.Sprintf("%s%-*s %s %*s", cursor, nameColWidth, name, bar, durColWidth, dur))
			}
			buf.WriteString("\n")
		}

		// Pad remaining lines
		for i := end - m.offset; i < m.height; i++ {
			buf.WriteString("\n")
		}
	}

	// Key hints or search input
	if m.searching {
		buf.WriteString(searchInputStyle.Render("/" + m.searchInput + "█"))
	} else if m.filtered != nil {
		hints := fmt.Sprintf("filter: %q (%d/%d) | n/N: cycle | esc: clear | enter: open job | q: quit",
			m.searchQuery, len(m.filtered), len(m.timeline.Entries))
		buf.WriteString(keyHintStyle.Render(hints))
	} else {
		buf.WriteString(keyHintStyle.Render("j/k: navigate | pgup/pgdn: page | /: filter | enter: open job | q: quit"))
	}

	return buf.String()
}

// renderTUIBar produces a waterfall bar using lipgloss colors.
func renderTUIBar(e buildkite.TimelineEntry, totalDur time.Duration, chartWidth int) string {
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

	if e.QueueDur > 0 && execStartPos <= queuePos {
		execStartPos = queuePos + 1
	}
	if e.ExecDur > 0 && execEndPos <= execStartPos {
		execEndPos = execStartPos + 1
	}
	execStartPos = clamp(execStartPos, 0, chartWidth)
	execEndPos = clamp(execEndPos, 0, chartWidth)

	var result strings.Builder

	// Leading spaces
	if queuePos > 0 {
		result.WriteString(strings.Repeat(" ", queuePos))
	}

	// Queue segment (gray)
	queueLen := execStartPos - queuePos
	if queueLen > 0 {
		queueStyle := lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)
		result.WriteString(queueStyle.Render(strings.Repeat("\u2591", queueLen)))
	}

	// Exec segment (state-colored)
	execLen := execEndPos - execStartPos
	if execLen > 0 {
		execStyle := lipgloss.NewStyle().Foreground(StateColorLG(e.State))
		result.WriteString(execStyle.Render(strings.Repeat("\u2593", execLen)))
	}

	// Trailing spaces
	usedWidth := execEndPos
	if remaining := chartWidth - usedWidth; remaining > 0 {
		result.WriteString(strings.Repeat(" ", remaining))
	}

	return result.String()
}
