package ui

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gdey/markdownshell/collection"
	"github.com/gdey/markdownshell/library"
)

// startFolders returns the folders a start screen listing of dir shows,
// by rel, with their absolute paths, and those of them whose
// .mdsh.yaml can be saved, in path order.
func startFolders(dir string, l library.Listing) (map[string]string, []string) {
	folders := map[string]string{}
	add := func(rel string) {
		if _, ok := folders[rel]; !ok {
			folders[rel] = filepath.Join(dir, filepath.FromSlash(rel))
		}
	}
	for _, c := range l.Collections {
		add(c.Rel)
	}
	for _, f := range l.Files {
		if d := path.Dir(f.Rel); d != "." {
			add(d)
		} else {
			add("")
		}
	}
	var writable []string
	for rel, abs := range folders {
		if collection.Writable(abs) {
			writable = append(writable, rel)
		}
	}
	slices.Sort(writable)
	return folders, writable
}

// FolderForm is what the folder settings dialog edits.
type FolderForm struct {
	// Path is the folder's absolute path.
	Path     string              `json:"path"`
	Settings collection.Settings `json:"settings"`
	// Images are image files in the folder, for the icon and background.
	Images []string `json:"images"`
}

// maxImages is how many images FolderSettings offers.
const maxImages = 200

// folder returns the absolute path of rel, a folder the start screen
// lists, when its .mdsh.yaml can be saved.
func (a *App) folder(rel string) (string, error) {
	a.mu.Lock()
	abs, ok := a.startFolders[rel]
	a.mu.Unlock()
	if !ok {
		return "", errors.New("not a folder the start screen lists")
	}
	if !collection.Writable(abs) {
		return "", errors.New(abs + ": read only")
	}
	return abs, nil
}

// FolderSettings reads the .mdsh.yaml of rel, a folder the start screen
// lists, for the folder settings dialog.
func (a *App) FolderSettings(rel string) (FolderForm, error) {
	abs, err := a.folder(rel)
	if err != nil {
		return FolderForm{}, err
	}
	s, err := collection.Read(abs)
	if err != nil {
		return FolderForm{}, err
	}
	return FolderForm{Path: abs, Settings: s, Images: collection.Images(abs, maxImages)}, nil
}

// SetFolderSettings saves s as the .mdsh.yaml of rel, a folder the start
// screen lists. See collection.Write.
func (a *App) SetFolderSettings(rel string, s collection.Settings) error {
	abs, err := a.folder(rel)
	if err != nil {
		return err
	}
	return collection.Write(abs, s)
}

// ShowStartFolder makes the start screen list dir, as picked from the
// start screen: a folder on the listed folder's path, a folder under it,
// or the folder of a pinned or recent file. It takes only those, so the
// page can't have it list just any folder.
func (a *App) ShowStartFolder(dir string) error {
	cur, err := filepath.Abs(a.startDir())
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	s := a.settings.Get()
	ok := within(dir, cur) || within(cur, dir)
	for _, f := range slices.Concat(s.Pinned, s.Recent) {
		ok = ok || filepath.Dir(f) == dir
	}
	if !ok {
		return errors.New(dir + ": not a folder the start screen shows")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return errors.New(dir + ": not a folder")
	}
	a.mu.Lock()
	a.browsed = dir
	a.mu.Unlock()
	return nil
}

// within is true when path is dir or in it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ChooseStartFolder asks for a folder for the start screen to list,
// starting in the one it lists, and reports whether one was picked.
func (a *App) ChooseStartFolder(ctx context.Context) (bool, error) {
	dir, err := a.host.ChooseFolder(ctx, "Choose a folder to list", a.startDir())
	if err != nil || dir == "" {
		return false, err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return false, err
	}
	a.mu.Lock()
	a.browsed = dir
	a.mu.Unlock()
	return true, nil
}
