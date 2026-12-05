package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdey/markdownshell/session"
)

// starter is what a new file holds: a heading named for the file.
func starter(file string) []byte {
	title := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	return []byte("# " + title + "\n")
}

// createFile writes a new markdown file at file, adding .md if it has no
// extension, and returns its path. It holds a copy of template, or a
// heading if template is "". A file open in a tab is left alone, as
// replacing it would leave that tab showing what is no longer on disk.
func (a *App) createFile(file, template string) (string, error) {
	if filepath.Ext(file) == "" {
		file += ".md"
	}
	if a.openTab(file) != nil {
		return "", fmt.Errorf("%s is open in a tab; close it first", filepath.Base(file))
	}
	src := starter(file)
	if template != "" {
		var err error
		if src, err = os.ReadFile(template); err != nil {
			return "", err
		}
	}
	return file, os.WriteFile(file, src, 0o644)
}

// newFile asks where to make a new markdown file, makes it from
// template and opens it in w, as openIn does. It does nothing if the
// user cancels.
func (a *App) newFile(w *docWindow, template string) error {
	var win Window
	if w != nil {
		win = w.win
	}
	file, err := a.host.SaveFile(win, SaveFile{
		Message: "Create a new markdown file",
		Button:  "Create",
		Dir:     a.startDir(),
		Name:    "Untitled.md",
		Filter:  "Markdown",
		Pattern: "*.md;*.markdown",
	})
	if err != nil || file == "" {
		return err
	}
	if file, err = a.createFile(file, template); err != nil {
		return err
	}
	return a.openIn(w, file)
}

// newFromMenu runs File › New File…: the tab in front asks which
// template to start from. With no window open, or a page such as the
// changelog in front, there is no page to ask in, so it makes a blank
// file.
func (a *App) newFromMenu() {
	w := a.current()
	if t := a.currentTab(); t != nil && t.page == "" {
		t.emit(EmitMenu, "newfile")
		return
	}
	if err := a.newFile(w, ""); err != nil {
		a.host.ShowError(nil, err)
	}
}

// untitledIn makes an empty markdown file in dir for Finder's New
// mdsh Shell, named Untitled.md or, if that is taken, Untitled 2.md
// and so on, as Finder names a new folder. A file given for dir stands
// for the folder it is in. The file is a heading named for it, under
// front matter that sets the shell to shell unless shell is "", as a
// new session's is. It never replaces a file: each name is claimed with
// O_EXCL. It returns the new file's path.
func untitledIn(dir, shell string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("new markdown file: %q is not an absolute path", dir)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("new markdown file: %w", err)
	}
	if !fi.IsDir() {
		dir = filepath.Dir(dir)
	}
	for n := 1; n <= 1000; n++ {
		name := "Untitled.md"
		if n > 1 {
			name = fmt.Sprintf("Untitled %d.md", n)
		}
		file := filepath.Join(dir, name)
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("new markdown file: %w", err)
		}
		src := starter(file)
		if shell != "" {
			src = append([]byte("---\nmdsh:\n  shell: "+shell+"\n---\n\n"), src...)
		}
		_, err = f.Write(src)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(file)
			return "", fmt.Errorf("new markdown file: %w", err)
		}
		return file, nil
	}
	return "", fmt.Errorf("new markdown file: %s has Untitled.md through Untitled 1000.md already", dir)
}

// newFromFinder makes a new markdown file in dir, as untitledIn does,
// set to run in your login shell as New Session's files are, and opens
// it as if Finder had asked the app to open it, so a request
// that arrives before the app is up waits for it.
func (a *App) newFromFinder(dir string) {
	file, err := untitledIn(dir, session.LoginShell(os.Getenv))
	if err != nil {
		a.host.ShowError(nil, err)
		return
	}
	a.openFromSystem(file)
}
