package main

import (
	"charm.land/lipgloss/v2"
	"monks.co/run/internal/color"
)

var (
	headerStyle = lipgloss.NewStyle().Bold(true).MarginBottom(1).MarginTop(1)
	italicStyle = lipgloss.NewStyle().Italic(true)
)

// cliStyles holds formatting functions for CLI text output. When styled is
// false (non-TTY stdout), every formatter returns plain text without ANSI
// escape sequences.
type cliStyles struct {
	header func(string) string
	italic func(string) string
	taskID func(string) string
}

func newCLIStyles(styled bool) cliStyles {
	if !styled {
		return cliStyles{
			header: func(s string) string { return "\n" + s + "\n" },
			italic: func(s string) string { return s },
			taskID: func(s string) string { return s },
		}
	}
	return cliStyles{
		header: func(s string) string { return headerStyle.Render(s) },
		italic: func(s string) string { return italicStyle.Render(s) },
		taskID: color.RenderHash,
	}
}
