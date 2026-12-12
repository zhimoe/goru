//go:build windows

package tui

import "golang.org/x/sys/windows"

// prepareConsole switches the console code pages to UTF-8 for CJK and emoji
// input/output, returning a restore function. Bubble Tea owns raw mode and VT
// processing; Windows code pages are not covered by it (niya hit the same
// issue with legacy conhost).
func prepareConsole() func() {
	const utf8CodePage = 65001
	var (
		mode            uint32
		inputCP         uint32
		outputCP        uint32
		inputChanged    bool
		outputChanged   bool
		stdinIsConsole  = windows.GetConsoleMode(windows.Stdin, &mode) == nil
		stdoutIsConsole = windows.GetConsoleMode(windows.Stdout, &mode) == nil
	)
	if stdinIsConsole {
		if cp, err := windows.GetConsoleCP(); err == nil && cp != 0 && cp != utf8CodePage && windows.SetConsoleCP(utf8CodePage) == nil {
			inputCP = cp
			inputChanged = true
		}
	}
	if stdoutIsConsole {
		if cp, err := windows.GetConsoleOutputCP(); err == nil && cp != 0 && cp != utf8CodePage && windows.SetConsoleOutputCP(utf8CodePage) == nil {
			outputCP = cp
			outputChanged = true
		}
	}
	return func() {
		if inputChanged {
			_ = windows.SetConsoleCP(inputCP)
		}
		if outputChanged {
			_ = windows.SetConsoleOutputCP(outputCP)
		}
	}
}
