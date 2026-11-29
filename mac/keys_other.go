//go:build !darwin

package main

// Only macOS can type what the phone sends; elsewhere `haptipad run --print-keys` shows it.
func newSystemKeySink(logf func(string)) KeySink { return nil }
