module github.com/gdey/markdownshell/plugins/cast

go 1.27.0

require (
	github.com/gdey/markdownshell v0.0.0
	github.com/gdey/markdownshell/pluginabi v0.0.0
)

require (
	github.com/hinshun/vt10x v0.0.0-20220301184237-5011da428d02 // indirect
	golang.org/x/image v0.39.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// It draws with mdsh's own termrec, from the module it sits in, and
// speaks the pluginabi beside it.
replace (
	github.com/gdey/markdownshell => ../..
	github.com/gdey/markdownshell/pluginabi => ../../pluginabi
	// vt10x builds only for named systems; vt10x/ adds wasip1.
	github.com/hinshun/vt10x => ./vt10x
)
