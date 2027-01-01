package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func lipglossProfile() termenv.Profile { return lipgloss.ColorProfile() }

func setTrueColorProfile() { lipgloss.SetColorProfile(termenv.TrueColor) }

func restoreProfile(p termenv.Profile) { lipgloss.SetColorProfile(p) }
