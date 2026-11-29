//go:build !darwin

package main

// No menu bar outside macOS: the app runs as it is, and the log (and the terminal) say how things
// stand. `haptipad run` is the usual way to use the bridge here.
func runTray(a *App, openMenu bool) error {
	a.logf("No menu bar icon on this system: use `haptipad run` to pair a phone")
	<-a.quit
	return nil
}
