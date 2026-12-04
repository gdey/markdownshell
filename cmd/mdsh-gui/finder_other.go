//go:build !darwin

package main

// registerFinderService does nothing: the Finder service is macOS only.
func registerFinderService(func(dir string)) {}
