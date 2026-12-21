// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import "github.com/charmbracelet/lipgloss"

// Theme is a colour scheme for the interface.
type Theme struct {
	ID     string
	Label  string
	Accent lipgloss.Color // text and borders on the dark background
	Fill   lipgloss.Color // background of the logo, active buttons and search
	Select lipgloss.Color // background of the selected row and active tab
	OnFill lipgloss.Color // text on Fill and Select, chosen for contrast
}

// Themes are the colour schemes offered in Settings → Theme; the first is the default.
var Themes = []Theme{
	{ID: "purple", Label: "Purple", Accent: "#9B7BFF", Fill: "#7D56F4", Select: "#5A3FC0", OnFill: "#FFFFFF"},
	{ID: "blue", Label: "Blue", Accent: "#5AAEFF", Fill: "#1F6FD1", Select: "#174F94", OnFill: "#FFFFFF"},
	{ID: "teal", Label: "Teal", Accent: "#2DD4BF", Fill: "#0F766E", Select: "#115E59", OnFill: "#FFFFFF"},
	{ID: "green", Label: "Green", Accent: "#3DDC84", Fill: "#1E8449", Select: "#145A32", OnFill: "#FFFFFF"},
	{ID: "amber", Label: "Amber", Accent: "#FFB020", Fill: "#FFB020", Select: "#8A5A00", OnFill: "#1A1A1A"},
	{ID: "red", Label: "Red", Accent: "#FF6B6B", Fill: "#C62828", Select: "#8E1B1B", OnFill: "#FFFFFF"},
	{ID: "pink", Label: "Pink", Accent: "#FF79C6", Fill: "#C2185B", Select: "#880E4F", OnFill: "#FFFFFF"},
	{ID: "mono", Label: "Mono", Accent: "#E0E0E0", Fill: "#D0D0D0", Select: "#4A4A4A", OnFill: "#111111"},
	// ANSI colour numbers instead of fixed colours: follows the terminal's own palette.
	{ID: "terminal", Label: "Terminal colours", Accent: "12", Fill: "4", Select: "4", OnFill: "15"},
}

// ThemeByID returns the theme with the given id, or the default.
func ThemeByID(id string) Theme {
	for _, t := range Themes {
		if t.ID == id {
			return t
		}
	}
	return Themes[0]
}

// Neutral colours, the same in every theme.
var (
	colWhite  = lipgloss.Color("#FFFFFF")
	colText   = lipgloss.Color("252")
	colDim    = lipgloss.Color("243")
	colPanel  = lipgloss.Color("236")
	colButton = lipgloss.Color("238")
	colRed    = lipgloss.Color("#FF5F87")
	colGreen  = lipgloss.Color("#5FD787")

	rowStyle    = lipgloss.NewStyle().Foreground(colText)
	dimStyle    = lipgloss.NewStyle().Foreground(colDim)
	headerStyle = lipgloss.NewStyle().Foreground(colDim).Bold(true)
	tabStyle    = lipgloss.NewStyle().Foreground(colText).Background(colPanel).Padding(0, 2).MarginRight(1)
	buttonStyle = lipgloss.NewStyle().Foreground(colText).Background(colButton).Padding(0, 2)
	errStyle    = lipgloss.NewStyle().Foreground(colRed)
	okStyle     = lipgloss.NewStyle().Foreground(colGreen)

	labelStyle      = lipgloss.NewStyle().Foreground(colText).Width(16)
	inputBoxStyle   = lipgloss.NewStyle().Background(colPanel).Padding(0, 1)
	inputFocusStyle = inputBoxStyle.Background(colButton)
)

// Styles that follow the theme; set by applyTheme.
var (
	currentTheme      Theme
	logoStyle         lipgloss.Style
	tabActiveStyle    lipgloss.Style
	rowSelectedStyle  lipgloss.Style
	searchStyle       lipgloss.Style
	buttonActiveStyle lipgloss.Style
	boxStyle          lipgloss.Style
	titleStyle        lipgloss.Style
	labelFocusStyle   lipgloss.Style
	folderStyle       lipgloss.Style
)

func init() { applyTheme("") }

// applyTheme switches every themed style to the theme with the given id.
func applyTheme(id string) {
	t := ThemeByID(id)
	currentTheme = t
	logoStyle = lipgloss.NewStyle().Bold(true).Foreground(t.OnFill).Background(t.Fill).Padding(0, 1).MarginRight(1)
	// Select is dark in every theme, so white text works on it
	tabActiveStyle = tabStyle.Foreground(colWhite).Background(t.Select).Bold(true)
	rowSelectedStyle = lipgloss.NewStyle().Foreground(colWhite).Background(t.Select).Bold(true)
	searchStyle = lipgloss.NewStyle().Foreground(t.OnFill).Background(t.Fill).Bold(true)
	buttonActiveStyle = buttonStyle.Foreground(t.OnFill).Background(t.Fill).Bold(true)
	boxStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(t.Accent).Padding(1, 2)
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(t.Accent)
	labelFocusStyle = labelStyle.Foreground(t.Accent).Bold(true)
	folderStyle = lipgloss.NewStyle().Foreground(t.Accent).Bold(true)
}
