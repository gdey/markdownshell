//go:build server

package main

// nativeMenus says the app opens right-click menus of its own; Wails'
// server mode, for testing in a browser, has none, so the page draws a
// player's menu itself.
const nativeMenus = false
