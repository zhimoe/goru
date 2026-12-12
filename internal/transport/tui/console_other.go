//go:build !windows

package tui

func prepareConsole() func() {
	return func() {}
}
