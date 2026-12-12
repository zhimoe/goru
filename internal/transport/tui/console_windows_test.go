//go:build windows

package tui

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrepareConsoleRestoresCodePage(t *testing.T) {
	beforeIn, _ := windows.GetConsoleCP()
	beforeOut, _ := windows.GetConsoleOutputCP()
	restore := prepareConsole()
	restore()
	afterIn, _ := windows.GetConsoleCP()
	afterOut, _ := windows.GetConsoleOutputCP()
	if beforeIn != 0 && afterIn != beforeIn {
		t.Fatalf("input code page = %d, want %d", afterIn, beforeIn)
	}
	if beforeOut != 0 && afterOut != beforeOut {
		t.Fatalf("output code page = %d, want %d", afterOut, beforeOut)
	}
}
