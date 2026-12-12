package tui

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"
)

// The palette mirrors niya's Amber theme. Goru keeps the same text, surface,
// status, and border roles but uses Go cyan as the brand accent.
type palette struct {
	accent     string
	text       string
	muted      string
	dim        string
	background string
	surface    string
	selectedBg string
	border     string
	success    string
	error      string
	warning    string
	info       string
	link       string
	name       string
	colorsOn   bool
}

func loadPalette() palette {
	light := strings.EqualFold(strings.TrimSpace(os.Getenv("GORU_THEME")), "light")
	p := palette{name: "dark", colorsOn: colorsEnabled()}
	if light {
		p.name = "light"
		p.accent = "#00758F"
		p.text = "#252B35"
		p.muted = "#505C6B"
		p.dim = "#5D6878"
		p.background = "#F8F9FB"
		p.surface = "#EDEFF3"
		p.selectedBg = "#DEE5EE"
		p.border = "#A5AFBC"
		p.success = "#226B42"
		p.error = "#A72D40"
		p.warning = "#984716"
		p.info = "#245CA6"
		p.link = "#176B70"
	} else {
		p.accent = "#00ADD8"
		p.text = "#D9DEE7"
		p.muted = "#A0A8B5"
		p.dim = "#8993A2"
		p.background = "#17191E"
		p.surface = "#20242B"
		p.selectedBg = "#29303A"
		p.border = "#414954"
		p.success = "#8BCB9B"
		p.error = "#F08B92"
		p.warning = "#EBA477"
		p.info = "#8DB8F2"
		p.link = "#7CCAC9"
	}
	return p
}

func colorsEnabled() bool {
	if strings.TrimSpace(os.Getenv("NO_COLOR")) != "" {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb")
}

var theme = loadPalette()

func fg(c string) lipgloss.Style {
	if !theme.colorsOn {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(c))
}

func fgBold(c string) lipgloss.Style {
	return fg(c).Bold(true)
}

var (
	brandStyle   = fgBold(theme.accent)
	textStyle    = fg(theme.text)
	mutedStyle   = fg(theme.muted)
	dimStyle     = fg(theme.dim)
	borderStyle  = fg(theme.border)
	successStyle = fg(theme.success)
	errorStyle   = fgBold(theme.error)
	warningStyle = fg(theme.warning)
	infoStyle    = fg(theme.info)

	// Bars use the surface background for user messages and the input dock.
	userPrefixStyle = surfaceStyle(theme.accent, true)
	userTextStyle   = surfaceStyle(theme.text, false)
	inputFillStyle  = bgStyle(theme.surface)
	bannerRuleStyle = borderStyle
	panelStyle      = func() lipgloss.Style {
		s := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
		if theme.colorsOn {
			s = s.BorderForeground(lipgloss.Color(theme.border))
		}
		return s
	}()
	selectedRowStyle = func() lipgloss.Style {
		if !theme.colorsOn {
			return lipgloss.NewStyle().Bold(true)
		}
		return lipgloss.NewStyle().Background(lipgloss.Color(theme.selectedBg)).Foreground(lipgloss.Color(theme.text))
	}()
)

func surfaceStyle(c string, bold bool) lipgloss.Style {
	if !theme.colorsOn {
		return lipgloss.NewStyle()
	}
	s := lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Background(lipgloss.Color(theme.surface))
	if bold {
		s = s.Bold(true)
	}
	return s
}

func bgStyle(c string) lipgloss.Style {
	if !theme.colorsOn {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Background(lipgloss.Color(c))
}
