// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Loved-Ubuntu and Warp contributors

package ui

import "github.com/charmbracelet/lipgloss"

var (
	colAccent  = lipgloss.Color("#7D56F4")
	colAccent2 = lipgloss.Color("#5A3FC0")
	colWhite   = lipgloss.Color("#FFFFFF")
	colText    = lipgloss.Color("252")
	colDim     = lipgloss.Color("243")
	colPanel   = lipgloss.Color("236")
	colButton  = lipgloss.Color("238")
	colRed     = lipgloss.Color("#FF5F87")
	colGreen   = lipgloss.Color("#5FD787")

	logoStyle = lipgloss.NewStyle().Bold(true).Foreground(colWhite).Background(colAccent).Padding(0, 1).MarginRight(1)

	tabStyle       = lipgloss.NewStyle().Foreground(colText).Background(colPanel).Padding(0, 2).MarginRight(1)
	tabActiveStyle = tabStyle.Foreground(colWhite).Background(colAccent2).Bold(true)

	rowStyle         = lipgloss.NewStyle().Foreground(colText)
	rowSelectedStyle = lipgloss.NewStyle().Foreground(colWhite).Background(colAccent2).Bold(true)
	dimStyle         = lipgloss.NewStyle().Foreground(colDim)
	headerStyle      = lipgloss.NewStyle().Foreground(colDim).Bold(true)
	searchStyle      = lipgloss.NewStyle().Foreground(colWhite).Background(colAccent).Bold(true)

	buttonStyle       = lipgloss.NewStyle().Foreground(colText).Background(colButton).Padding(0, 2)
	buttonActiveStyle = buttonStyle.Foreground(colWhite).Background(colAccent).Bold(true)

	errStyle = lipgloss.NewStyle().Foreground(colRed)
	okStyle  = lipgloss.NewStyle().Foreground(colGreen)

	boxStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Padding(1, 2)
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)

	labelStyle      = lipgloss.NewStyle().Foreground(colText).Width(16)
	labelFocusStyle = labelStyle.Foreground(colAccent).Bold(true)
	inputBoxStyle   = lipgloss.NewStyle().Background(colPanel).Padding(0, 1)
	inputFocusStyle = inputBoxStyle.Background(colButton)
)
