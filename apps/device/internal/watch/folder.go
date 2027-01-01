package watch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// settles is how long nothing was written to a file for it to be whole: until then it is one that comes.
	settles = 5 * time.Second
	// folderMost is how much a folder may hold.
	folderMost = 5000
)

// PlaceError is why a folder cannot be looked at, which does not end by itself.
type PlaceError string

func (e PlaceError) Error() string { return string(e) }

// Folder is one that is looked at, by the names, sizes and times of what is in it. Nothing is opened.
type Folder struct{ was map[string]string }

// Look is a line for each thing in a folder, by name. What is hidden is not told, and a file that is being
// written is as it was before, or not there yet.
func (f *Folder) Look(place string, now time.Time) ([]string, error) {
	path, err := folderAt(place)
	if err != nil {
		return nil, err
	}
	all, err := os.ReadDir(path)
	switch {
	case errors.Is(err, fs.ErrPermission):
		return nil, PlaceError(fmt.Sprintf("the system does not let this app look into %s", place))
	case errors.Is(err, fs.ErrNotExist):
		return nil, PlaceError(fmt.Sprintf("there is no folder %s", place))
	case err != nil:
		return nil, PlaceError(fmt.Sprintf("%s cannot be read as a folder", place))
	case len(all) > folderMost:
		return nil, PlaceError(fmt.Sprintf("%s holds more than %d things", place, folderMost))
	}
	lines, there := make([]string, 0, len(all)), make(map[string]string, len(all))
	for _, e := range all {
		if hidden(e.Name()) {
			continue
		}
		line := e.Name() + ", a folder"
		if !e.IsDir() {
			is, err := e.Info()
			if err != nil { // it went just now
				continue
			}
			line = fmt.Sprintf("%s, %s, changed %s", e.Name(), size(is.Size()), is.ModTime().Format("2 Jan 2006 15:04"))
			if age := now.Sub(is.ModTime()); age >= 0 && age < settles {
				was, before := f.was[e.Name()]
				if !before {
					continue
				}
				line = was
			}
		}
		there[e.Name()] = line
		lines = append(lines, line)
	}
	f.was = there
	return lines, nil
}

// Names are the lines of a folder by name alone, for whoever judges what came and what went: a size and a time
// say nothing to a small model. What is another by now came, and did not go.
func Names(came, went []string) (now, gone []string) {
	for _, s := range went {
		gone = append(gone, nameIn(s))
	}
	for _, s := range came {
		name := nameIn(s)
		if at := slices.Index(gone, name); at >= 0 {
			gone, name = slices.Delete(gone, at, at+1), name+", changed"
		}
		now = append(now, name)
	}
	return now, gone
}

// about is what a line has after the name of a file or a folder.
var about = regexp.MustCompile(`, (?:a folder|[\d.]+ (?:GB|MB|KB|bytes), changed [^,]*)$`)

func nameIn(line string) string { return about.ReplaceAllString(line, "") }

func hidden(name string) bool { return strings.HasPrefix(name, ".") }

// folderAt is where a folder lies that is called as people write it: ~/Downloads. A hidden one is not looked at,
// nor is one that another name leads to: programs keep there what is nobody else's business, as keys.
func folderAt(place string) (string, error) {
	path := filepath.FromSlash(strings.TrimSpace(place))
	if in, home := strings.CutPrefix(path, "~"); home && (in == "" || os.IsPathSeparator(in[0])) {
		at, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home folder: %w", err)
		}
		path = filepath.Join(at, in)
	}
	if !filepath.IsAbs(path) {
		return "", PlaceError(fmt.Sprintf("%s does not say where that folder is", place))
	}
	leads := path
	if at, err := filepath.EvalSymlinks(path); err == nil {
		leads = at
	}
	for _, p := range []string{path, leads} {
		if slices.ContainsFunc(strings.Split(filepath.ToSlash(filepath.Clean(p)), "/"), hidden) {
			return "", PlaceError(fmt.Sprintf("%s is a hidden folder, and those are not looked at", place))
		}
	}
	return path, nil
}

// size is how large a file is, as people say it.
func size(n int64) string {
	for _, u := range []struct {
		of   int64
		name string
	}{{1e9, "GB"}, {1e6, "MB"}, {1e3, "KB"}} {
		if n >= u.of {
			return fmt.Sprintf("%.1f %s", float64(n)/float64(u.of), u.name)
		}
	}
	return fmt.Sprintf("%d bytes", n)
}
