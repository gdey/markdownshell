//go:build !server

package main

// nativeMenus says the app opens right-click menus of its own; Wails'
// server mode, for testing in a browser, has none.
const nativeMenus = true
