package tui

import "testing"

func TestPaletteFollowsAgySchemes(t *testing.T) {
	t.Setenv("MOTE_THEME", "")
	dark := loadPalette()
	if dark.name != "dark" {
		t.Fatalf("default theme name = %q, want dark", dark.name)
	}
	if dark.accent != "#8AB4F8" || dark.text != "#E8EAED" || dark.muted != "#9AA0A6" || dark.dim != "#80868B" ||
		dark.border != "#3C4043" || dark.success != "#81C995" || dark.error != "#F28B82" || dark.warning != "#F9AB00" ||
		dark.tool != "#FDD663" || dark.task != "#D7AEFB" {
		t.Fatalf("dark palette drifted from agy's dark scheme: %+v", dark)
	}
	if dark.background != "" {
		t.Fatalf("dark background = %q, want transparent terminal background", dark.background)
	}

	t.Setenv("MOTE_THEME", "light")
	light := loadPalette()
	if light.name != "light" {
		t.Fatalf("light theme name = %q, want light", light.name)
	}
	if light.accent != "#4285F4" || light.text != "#202124" || light.muted != "#5F6368" || light.dim != "#80868B" ||
		light.border != "#DADCE0" || light.success != "#188038" || light.error != "#D93025" || light.warning != "#E37400" ||
		light.tool != "#E37400" || light.task != "#9334E6" {
		t.Fatalf("light palette drifted from agy's light scheme: %+v", light)
	}
	if light.background == "" {
		t.Fatal("light theme must paint an explicit background")
	}
}

func TestColorsEnabledHonorsNoColor(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "1")
	if colorsEnabled() {
		t.Fatal("NO_COLOR must disable colors")
	}
	t.Setenv("NO_COLOR", "")
	if !colorsEnabled() {
		t.Fatal("colors should be enabled for xterm-256color without NO_COLOR")
	}
}
