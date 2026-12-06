module github.com/gdey/markdownshell/examples/plugins/slider

go 1.27

require github.com/gdey/markdownshell/pluginabi v0.0.0

// In this repository the example builds against the pluginabi beside
// it. A plugin of your own drops this line and requires a version:
// go get github.com/gdey/markdownshell/pluginabi
replace github.com/gdey/markdownshell/pluginabi => ../../../pluginabi
