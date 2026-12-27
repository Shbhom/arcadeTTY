package arcade

import (
	"strings"

	"charm.land/lipgloss/v2"
)

var (
	// Palette
	colPrimary = lipgloss.Color("#7DD3FC")
	colAccent  = lipgloss.Color("#F472B6")
	colSuccess = lipgloss.Color("#4ADE80")
	colError   = lipgloss.Color("#F87171")
	colWarning = lipgloss.Color("#FBBF24")
	colMuted   = lipgloss.Color("#6B7280")
	colBorder  = lipgloss.Color("#334155")
	colSurface = lipgloss.Color("#1E293B")
	colWhite   = lipgloss.Color("#F1F5F9")
	colGold    = lipgloss.Color("#FBBF24")
	colSilver  = lipgloss.Color("#CBD5E1")
	colBronze  = lipgloss.Color("#B45309")

	// Banner
	bannerTitleStyle = lipgloss.NewStyle().
				Foreground(colPrimary).
				Bold(true)

	bannerSubtitleStyle = lipgloss.NewStyle().
				Foreground(colMuted).
				Italic(true)

	// User badge (@name)
	userBadgeStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#0F172A")).
			Background(colPrimary).
			Bold(true).
			Padding(0, 1)

	// Headings
	headingStyle = lipgloss.NewStyle().
			Foreground(colWhite).
			Bold(true)

	subheadingStyle = lipgloss.NewStyle().
			Foreground(colMuted)

	// Menu items
	menuItemStyle = lipgloss.NewStyle().
			Foreground(colWhite).
			Padding(0, 2)

	menuItemSelectedStyle = lipgloss.NewStyle().
				Foreground(colPrimary).
				Bold(true).
				Background(colSurface).
				Padding(0, 2)

	// Input box
	inputBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colPrimary).
			Padding(0, 1).
			Width(42)

	inputBoxErrorStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colError).
				Padding(0, 1).
				Width(42)

	cursorStyle = lipgloss.NewStyle().
			Foreground(colPrimary).
			Bold(true)

	placeholderStyle = lipgloss.NewStyle().
				Foreground(colMuted).
				Italic(true)

	// Key hints
	hintKeyStyle = lipgloss.NewStyle().
			Foreground(colPrimary).
			Bold(true)

	hintTextStyle = lipgloss.NewStyle().
			Foreground(colMuted)

	// Status text
	successStyle = lipgloss.NewStyle().
			Foreground(colSuccess)

	errorStyle = lipgloss.NewStyle().
			Foreground(colError)

	warningStyle = lipgloss.NewStyle().
			Foreground(colWarning)

	mutedStyle = lipgloss.NewStyle().
			Foreground(colMuted)

	// Leaderboard tabs
	tabActiveStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#0F172A")).
			Background(colPrimary).
			Bold(true).
			Padding(0, 2).
			MarginRight(1)

	tabInactiveStyle = lipgloss.NewStyle().
				Foreground(colMuted).
				Padding(0, 2).
				MarginRight(1)

	// High score table
	rankGold   = lipgloss.NewStyle().Foreground(colGold).Bold(true)
	rankSilver = lipgloss.NewStyle().Foreground(colSilver).Bold(true)
	rankBronze = lipgloss.NewStyle().Foreground(colBronze).Bold(true)
	rankNormal = lipgloss.NewStyle().Foreground(colMuted)

	scoreValueStyle = lipgloss.NewStyle().
			Foreground(colWarning).
			Bold(true)

	tableHeaderStyle = lipgloss.NewStyle().
				Foreground(colPrimary).
				Bold(true)

	// Misc
	dividerStyle = lipgloss.NewStyle().
			Foreground(colBorder)
)

const (
	contentWidth = 50
	bannerArt    = ` ▄▀█ █▀█ █▀▀ ▄▀█ █▀▄ █▀▀
 █▀█ █▀▄ █▄▄ █▀█ █▄▀ ██▄`
)

func renderBanner() string {
	return bannerTitleStyle.Render(bannerArt)
}

func divider() string {
	return dividerStyle.Render(strings.Repeat("─", contentWidth))
}

func keyHints(pairs ...string) string {
	if len(pairs)%2 != 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(pairs); i += 2 {
		if i > 0 {
			b.WriteString(hintTextStyle.Render("  ·  "))
		}
		b.WriteString(hintKeyStyle.Render(pairs[i]))
		b.WriteString(" ")
		b.WriteString(hintTextStyle.Render(pairs[i+1]))
	}
	return b.String()
}

func renderTab(label string, active bool) string {
	if active {
		return tabActiveStyle.Render(label)
	}
	return tabInactiveStyle.Render(label)
}
