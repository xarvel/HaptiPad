//go:build !darwin

package main

// Virtual HID devices exist only on macOS: elsewhere Mac games are not there to see them.
func newHIDSystem() hidSystem { return noHID{why: "only on macOS"} }
