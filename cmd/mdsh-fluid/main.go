// mdsh-fluid is mdsh's desktop window drawn with FluidUI, Wails' GPU-drawn
// toolkit, instead of a web view. It is a fork of mdsh-gui to try FluidUI
// out: the running, editing and saving are mdsh-gui's own notebook package,
// in process, and only the drawing is new. See README.md for what it has
// and what it lacks.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: mdsh-fluid [file.md ... | folder]\n\n"+
			"With no file, the start screen lists the markdown files under the\n"+
			"current folder, or under folder.\n")
		flag.PrintDefaults()
	}
	runAll := flag.Bool("run-all", false, "run every block of the files named once they open")
	view := flag.String("view", "notebook", "how the files named open: notebook or source")
	flag.Parse()
	if *view != "notebook" && *view != "source" {
		fmt.Fprintln(os.Stderr, "mdsh-fluid: --view is notebook or source")
		os.Exit(2)
	}

	root, files, err := startArgs(flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "mdsh-fluid:", err)
		os.Exit(2)
	}
	a := newApp(root)
	a.runAll = *runAll
	a.sourceView = *view == "source"

	app := application.New(application.Options{
		Name:        "mdsh-fluid",
		Description: "mdsh, drawn with FluidUI",
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Title: "mdsh-fluid", Width: 1100, Height: 760, MinWidth: 640, MinHeight: 420,
		Content: window.Content(func() fluidui.Element { return a.content(files) },
			window.WithView(func(v *window.View) { a.ui = v.UI })),
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
	a.closeAll()
}

// startArgs sorts the command line into the folder the start screen lists
// and the files to open.
func startArgs(args []string) (root string, files []string, err error) {
	root, err = os.Getwd()
	if err != nil {
		return "", nil, err
	}
	for _, arg := range args {
		fi, err := os.Stat(arg)
		if err != nil {
			return "", nil, err
		}
		abs, err := filepath.Abs(arg)
		if err != nil {
			return "", nil, err
		}
		if fi.IsDir() {
			root = abs
			continue
		}
		files = append(files, abs)
	}
	if len(files) > 0 && len(args) == len(files) {
		root = filepath.Dir(files[0])
	}
	return root, files, nil
}
