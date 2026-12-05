module github.com/gdey/markdownshell/plugins/mermaid

// The exact Go release, so the module CI builds is the one committed
// in plugin/bundled.
go 1.27.0

require (
	github.com/gdey/markdownshell/pluginabi v0.0.0
	github.com/zkrebbekx/go-mermaid v0.1.6
)

require (
	github.com/srwiley/oksvg v0.0.0-20221011165216-be6e8873101c // indirect
	github.com/srwiley/rasterx v0.0.0-20220730225603-2ab79fcdd4ef // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/net v0.58.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

// mdsh bundles this plugin, so it builds against the pluginabi beside
// it.
replace github.com/gdey/markdownshell/pluginabi => ../../pluginabi
