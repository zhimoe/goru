package tui

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"
)

// The palette follows Agy's built-in "dark" and "light" CLI color schemes
// (Material tones): a blue accent, neutral grays for surfaces and borders, and
// green/red/amber status colors with yellow tool and purple task accents. Like
// Agy's dark scheme, the dark palette leaves the terminal background untouched
// so it blends with the user's terminal theme.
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
	tool       string
	task       string
	thought    string
	diffAddBg  string
	diffDelBg  string

	// Code-block syntax colors (Chroma roles) from the same Agy scheme.
	codeKeyword  string
	codeString   string
	codeFunction string
	codeVariable string
	codeType     string
	codeComment  string

	name     string
	colorsOn bool
}

func loadPalette() palette {
	light := strings.EqualFold(strings.TrimSpace(os.Getenv("MOTE_THEME")), "light")
	p := palette{name: "dark", colorsOn: colorsEnabled()}
	if light {
		p.name = "light"
		p.accent = "#4285F4"
		p.text = "#202124"
		p.muted = "#5F6368"
		p.dim = "#80868B"
		p.background = "#FFFFFF"
		p.surface = "#F1F3F4"
		p.selectedBg = "#D2E3FC"
		p.border = "#DADCE0"
		p.success = "#188038"
		p.error = "#D93025"
		p.warning = "#E37400"
		p.info = "#1A73E8"
		p.link = "#1A73E8"
		p.tool = "#E37400"
		p.task = "#9334E6"
		p.thought = "#3C4043"
		p.diffAddBg = "#E6F4EA"
		p.diffDelBg = "#FCE8E6"
		p.codeKeyword = "#770088"
		p.codeString = "#008800"
		p.codeFunction = "#0000FF"
		p.codeVariable = "#0055AA"
		p.codeType = "#008855"
		p.codeComment = "#80868B"
	} else {
		// Dark keeps background empty: the terminal background shows through.
		p.accent = "#8AB4F8"
		p.text = "#E8EAED"
		p.muted = "#9AA0A6"
		p.dim = "#80868B"
		p.background = ""
		p.surface = "#282A2E"
		p.selectedBg = "#303A50"
		p.border = "#3C4043"
		p.success = "#81C995"
		p.error = "#F28B82"
		p.warning = "#F9AB00"
		p.info = "#75B3DB"
		p.link = "#8AB4F8"
		p.tool = "#FDD663"
		p.task = "#D7AEFB"
		p.thought = "#BDC1C6"
		p.diffAddBg = "#0D2E16"
		p.diffDelBg = "#3C0000"
		p.codeKeyword = "#D8884B"
		p.codeString = "#97C67B"
		p.codeFunction = "#75B3DB"
		p.codeVariable = "#B5BCC5"
		p.codeType = "#EEDE7B"
		p.codeComment = "#80868B"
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

func fgBg(c, bg string) lipgloss.Style {
	if !theme.colorsOn {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Background(lipgloss.Color(bg))
}

func selectedStyle() lipgloss.Style {
	if !theme.colorsOn {
		return lipgloss.NewStyle().Bold(true)
	}
	return lipgloss.NewStyle().Bold(true).Background(lipgloss.Color(theme.selectedBg)).Foreground(lipgloss.Color(theme.text))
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
	toolStyle    = fg(theme.tool)
	taskStyle    = fg(theme.task)
	thoughtStyle = fg(theme.thought)

	// User turns use Agy's flat prompt row: a bold accent ❯ with no bubble.
	userPrefixStyle = fgBold(theme.accent)
	userTextStyle   = fg(theme.text)

	bannerRuleStyle = borderStyle

	diffAddStyle = fgBg(theme.success, theme.diffAddBg)
	diffDelStyle = fgBg(theme.error, theme.diffDelBg)

	panelStyle = func() lipgloss.Style {
		s := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1, 2)
		if theme.colorsOn {
			s = s.BorderForeground(lipgloss.Color(theme.border))
		}
		return s
	}()
	selectedRowStyle = selectedStyle()
)
