package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"monks.co/run/internal/color"
	"monks.co/run/internal/help"
	"monks.co/run/logview"
)

type styles struct {
	menuWidth, menuHeight             int
	logWidth, logHeight               int
	inlineHelpWidth, inlineHelpHeight int
	inlineHelp                        *help.Styles

	renderMenuItem func(id, spinner, marker string, index int, isSelected bool) string

	includeHeader, includeFooter, includeInlineHelp bool
	headerLine, footerLine                          string

	menu                     lipgloss.Style
	log                      *logview.Styles
	headerLeft, headerRight  lipgloss.Style
	footer                   lipgloss.Style
	lineStatus, searchStatus lipgloss.Style
}

var globalStyleCache = map[styleCacheKey]*styles{}

type styleCacheKey struct {
	width, height int
	focus         focusArea
}

func (m *tuiModel) styles(width, height int, focus focusArea) *styles {
	key := styleCacheKey{width, height, focus}
	if cached, isCached := globalStyleCache[key]; isCached {
		return cached
	}

	out := &styles{}
	globalStyleCache[key] = out

	menuItemRenderer := func(indent string, focused bool) func(id, spinner, marker string, index int, isSelected bool) string {
		itemStyle := lipgloss.NewStyle().Foreground(color.XXXLight).Inline(true).MaxWidth(out.menuWidth).Width(out.menuWidth)
		return func(id, spinner, marker string, index int, isSelected bool) string {
			taskStyle := lipgloss.NewStyle().Foreground(color.Hash(id)).Inline(true)
			line := fmt.Sprintf("%s%s %s %2.1d %s", indent, marker, spinner, index, taskStyle.Render("• "+id))
			if focused {
				return itemStyle.Render(line)
			}
			return line
		}
	}

	// set width stuff
	switch focus {
	case focusLogs, focusSearch:
		switch {
		case width < 64:
			out.menuWidth = 0
			out.logWidth = width
			out.renderMenuItem = func(id, spinner, marker string, index int, isSelected bool) string {
				return ""
			}
		case width < 128:
			out.menuWidth = min(width, 8)
			out.logWidth = max(0, width-out.menuWidth)
			out.renderMenuItem = func(id, spinner, marker string, index int, isSelected bool) string {
				dotStyle := lipgloss.NewStyle().Foreground(color.Hash(id)).Underline(isSelected).Inline(true)
				return fmt.Sprintf("%s %2.1d %s", spinner, index, dotStyle.Render("•"))
			}
		case width < 256:
			out.menuWidth = min(width, m.longestIDLength+11)
			out.logWidth = max(0, width-out.menuWidth)
			out.renderMenuItem = menuItemRenderer("", false)
		default:
			out.menuWidth = min(width, m.longestIDLength+19)
			out.logWidth = max(0, width-out.menuWidth)
			out.renderMenuItem = menuItemRenderer("  ", false)
		}
	case focusMenu:
		indent := ""
		switch {
		case width < 32:
			out.menuWidth = width
			out.logWidth = 0
		case width < 256:
			out.menuWidth = min(width, m.longestIDLength+11)
			out.logWidth = max(0, width-out.menuWidth)
		default:
			out.menuWidth = min(width, m.longestIDLength+19)
			out.logWidth = max(0, width-out.menuWidth)
			indent = "  "
		}
		out.renderMenuItem = menuItemRenderer(indent, true)
	}

	logsFocused := focus == focusLogs || focus == focusSearch
	headerLine := func() string {
		return hr(out.menuWidth, !logsFocused) + hr(out.logWidth, logsFocused)
	}

	// set height stuff
	switch {
	case height <= 2:
		// no header or footer
		out.menuHeight, out.logHeight = height, height
	case height <= 4:
		// add footer
		out.includeFooter = true
		out.menuHeight, out.logHeight = height-1, height-1
		out.footer = footerStyle
	case height < 12:
		// add header
		out.includeHeader, out.includeFooter = true, true
		out.menuHeight, out.logHeight = height-2, height-2
		out.headerLeft, out.headerRight = headerShortActive, headerShortInactive
		if logsFocused {
			out.headerLeft, out.headerRight = headerShortInactive, headerShortActive
		}
		out.footer = footerStyle
	case height < 24:
		// big header
		out.includeHeader, out.includeFooter = true, true
		out.headerLine = headerLine()
		out.menuHeight, out.logHeight = height-3, height-3
		out.headerLeft, out.headerRight = headerTall, headerTall
		out.footer = footerStyle
	default:
		// big footer with help
		out.includeHeader, out.includeFooter = true, true
		out.headerLine = headerLine()
		out.footerLine = out.headerLine
		out.includeInlineHelp = true
		out.inlineHelpWidth, out.inlineHelpHeight = width-4, 2
		out.menuHeight, out.logHeight = height-6, height-6
		out.headerLeft, out.headerRight = headerTall, headerTall
		out.footer = footerStyle
	}

	// these are just derived from the dimensions
	out.menu = lipgloss.NewStyle().
		Width(out.menuWidth).MaxWidth(out.menuWidth).
		Height(out.menuHeight).MaxHeight(out.menuHeight)
	out.log = &logview.Styles{
		Log: lipgloss.NewStyle().
			Foreground(color.XXXLight).
			Width(out.logWidth).MaxWidth(out.logWidth).
			Height(out.logHeight).MaxHeight(out.logHeight),
	}
	out.headerLeft = out.headerLeft.
		Width(out.menuWidth).MaxWidth(out.menuWidth).
		Height(1).MaxHeight(1)
	out.headerRight = out.headerRight.
		Width(out.logWidth).MaxWidth(out.logWidth).
		Height(1).MaxHeight(1)
	out.footer = out.footer.Width(width).MaxWidth(width).
		Height(1).MaxHeight(1 + out.inlineHelpHeight)

	// these are staic
	out.inlineHelp = inlineHelp

	return out
}

var (
	headerTall = lipgloss.NewStyle().
			Padding(0, 2).
			Foreground(color.Yellow).
			Bold(true)
	headerShortActive = lipgloss.NewStyle().
				Padding(0, 2).
				Background(color.Light).
				Foreground(color.XXXDark).
				Bold(true).
				Underline(true)
	headerShortInactive = lipgloss.NewStyle().
				Padding(0, 2).
				Foreground(color.XXLight)
	footerStyle = lipgloss.NewStyle().
			Padding(0, 2).
			Foreground(color.XXLight)

	inlineHelp = &help.Styles{
		Keys: lipgloss.NewStyle().
			Italic(true).
			Foreground(color.XXLight),
		Desc: lipgloss.NewStyle().
			Foreground(color.XLight),
	}
)

func hr(width int, emphasize bool) string {
	if emphasize {
		return lipgloss.NewStyle().Foreground(color.Yellow).Render(strings.Repeat("─", width))
	} else {
		return lipgloss.NewStyle().Foreground(color.XDark).Render(strings.Repeat("─", width))
	}
}
