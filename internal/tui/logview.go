package tui

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/viewport"
	"github.com/amrmahdi/bkslow/internal/logparse"
)

type logViewKeyMap struct {
	Search    key.Binding
	NextMatch key.Binding
	PrevMatch key.Binding
	Back      key.Binding
	Quit      key.Binding
}

var logViewKeys = logViewKeyMap{
	Search:    key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
	NextMatch: key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "next match")),
	PrevMatch: key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "prev match")),
	Back:      key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
	Quit:      key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
}

type logViewModel struct {
	viewport    viewport.Model
	title       string
	content     string // stored for search
	lines       int
	width       int
	height      int
	ready       bool
	searching   bool
	searchInput string
	searchQuery string
}

func newLogView(sectionName string, rawLines []string) logViewModel {
	// Strip ANSI from all lines
	var cleaned []string
	for _, line := range rawLines {
		cleaned = append(cleaned, logparse.StripANSI(line))
	}

	content := strings.Join(cleaned, "\n")

	m := logViewModel{
		title:   sectionName,
		lines:   len(cleaned),
		content: content,
	}

	vp := viewport.New()
	vp.SetContent(content)
	vp.HighlightStyle = highlightStyle
	vp.SelectedHighlightStyle = selectedHighlightStyle
	m.viewport = vp
	return m
}

func (m logViewModel) IsSearching() bool {
	return m.searching
}

func (m logViewModel) setSize(w, h int) logViewModel {
	m.width = w
	// Reserve 2 lines: title bar + key hints
	m.height = h - 2
	if m.height < 1 {
		m.height = 1
	}
	m.viewport.SetWidth(w)
	m.viewport.SetHeight(m.height)
	m.ready = true
	return m
}

func (m logViewModel) Update(msg tea.Msg) (logViewModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		// Search mode input handling
		if m.searching {
			switch {
			case key.Matches(msg, key.NewBinding(key.WithKeys("enter"))):
				m.searchQuery = m.searchInput
				m.searching = false
				if m.searchQuery != "" {
					m.applySearch()
				} else {
					m.viewport.ClearHighlights()
				}
				return m, nil
			case key.Matches(msg, key.NewBinding(key.WithKeys("esc"))):
				m.searching = false
				m.searchInput = ""
				m.searchQuery = ""
				m.viewport.ClearHighlights()
				return m, nil
			case key.Matches(msg, key.NewBinding(key.WithKeys("backspace"))):
				if len(m.searchInput) > 0 {
					_, size := utf8.DecodeLastRuneInString(m.searchInput)
					m.searchInput = m.searchInput[:len(m.searchInput)-size]
				}
				return m, nil
			default:
				if msg.Text != "" {
					m.searchInput += msg.Text
				}
				return m, nil
			}
		}

		switch {
		case key.Matches(msg, logViewKeys.Search):
			m.searching = true
			m.searchInput = ""
			return m, nil
		case key.Matches(msg, logViewKeys.NextMatch):
			m.viewport.HighlightNext()
			return m, nil
		case key.Matches(msg, logViewKeys.PrevMatch):
			m.viewport.HighlightPrevious()
			return m, nil
		}
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

func (m *logViewModel) applySearch() {
	re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(m.searchQuery))
	if err != nil {
		return
	}
	matches := re.FindAllStringIndex(m.content, -1)
	m.viewport.SetHighlights(matches)
}

func (m logViewModel) View() string {
	if !m.ready {
		return "initializing..."
	}

	var buf strings.Builder

	// Title bar
	pct := m.viewport.ScrollPercent() * 100
	title := fmt.Sprintf(" %s (%d lines) %.0f%%", m.title, m.lines, pct)
	titleBar := viewportTitleStyle.Width(m.width).Render(title)
	buf.WriteString(titleBar)
	buf.WriteString("\n")

	// Viewport content
	buf.WriteString(m.viewport.View())
	buf.WriteString("\n")

	// Key hints or search input
	if m.searching {
		buf.WriteString(searchInputStyle.Render("/" + m.searchInput + "█"))
	} else {
		hints := "esc: back | q: quit | j/k/arrows: scroll | /: search"
		if m.searchQuery != "" {
			hints += " | n/N: next/prev match"
		}
		buf.WriteString(keyHintStyle.Render(hints))
	}

	return buf.String()
}
