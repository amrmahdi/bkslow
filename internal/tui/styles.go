package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// StateColorLG maps a Buildkite job state to a lipgloss color.
func StateColorLG(state string) color.Color {
	switch state {
	case "passed":
		return lipgloss.Green
	case "failed", "timed_out":
		return lipgloss.Red
	case "running", "assigned":
		return lipgloss.Yellow
	case "canceled", "canceling":
		return lipgloss.Magenta
	case "soft_failed":
		return lipgloss.Yellow
	default:
		return lipgloss.BrightBlack
	}
}

var (
	statusBarStyle = lipgloss.NewStyle().
			Background(lipgloss.BrightBlack).
			Foreground(lipgloss.White).
			PaddingLeft(1).
			PaddingRight(1)

	breadcrumbStyle = lipgloss.NewStyle().
			Foreground(lipgloss.BrightCyan).
			Bold(true)

	keyHintStyle = lipgloss.NewStyle().
			Foreground(lipgloss.BrightBlack)

	selectedStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.White)

	normalStyle = lipgloss.NewStyle()

	errorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Red)

	spinnerStyle = lipgloss.NewStyle().
			Foreground(lipgloss.BrightCyan)

	viewportTitleStyle = lipgloss.NewStyle().
				Background(lipgloss.BrightBlack).
				Foreground(lipgloss.White).
				PaddingLeft(1).
				PaddingRight(1)

	searchInputStyle = lipgloss.NewStyle().
				Foreground(lipgloss.BrightYellow)

	highlightStyle = lipgloss.NewStyle().
			Background(lipgloss.Yellow).
			Foreground(lipgloss.Black)

	selectedHighlightStyle = lipgloss.NewStyle().
				Background(lipgloss.BrightGreen).
				Foreground(lipgloss.Black)
)
