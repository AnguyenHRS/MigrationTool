package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Phase 20v (decisions.md 2026-11-11): with hotel workspaces on, the export folder is a
// subfolder of the selected hotel's folder. The hotel folder itself holds .env, tokens.csv and
// settings.json, and mapping, catalogue and runs belong to the tool, so none of them may be read
// as an export or have files sorted into Success, Failed or Pending.

// reservedHotelDirs are the hotel folder's own subfolders, never an export folder.
var reservedHotelDirs = []string{"mapping", "catalogue", "runs"}

// checkExportFolder tells whether folder may be the export folder; it takes a.mu itself. An
// empty folder clears the choice and is allowed; working-folder mode accepts any folder.
func (a *App) checkExportFolder(folder string) error {
	a.mu.Lock()
	on, h := a.hotelsOn, a.hotel
	a.mu.Unlock()
	if !on || strings.TrimSpace(folder) == "" {
		return nil
	}
	if h == nil {
		return errors.New("no hotel selected: pick or add a hotel on Home")
	}
	refused := fmt.Errorf("choose a folder inside %s (not the hotel folder itself, nor its mapping, catalogue or runs folder)", filepath.Join(hotelsDir, h.Key()))
	dir, err := resolve(a.abs(strings.TrimSpace(folder)))
	if err != nil {
		return refused
	}
	hotel, err := resolve(a.hotelsPath(h.Key()))
	if err != nil {
		return refused
	}
	// Lowercased: Windows paths are case-insensitive, so "RUNS" or "Hotels\x" are the same folders.
	rel, err := filepath.Rel(strings.ToLower(hotel), strings.ToLower(dir))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return refused
	}
	first := strings.SplitN(rel, string(filepath.Separator), 2)[0]
	for _, r := range reservedHotelDirs {
		if first == r {
			return refused
		}
	}
	return nil
}

// resolve makes p absolute and clean and follows links, so a link inside the hotel folder that
// points elsewhere is judged by where it points. It walks the path part by part and follows
// symlinks and Windows junctions (os.Lstat reports a junction as irregular, and
// filepath.EvalSymlinks leaves it as it is since Go 1.23). The parts of a folder not made yet
// (typed) are kept as they are.
func resolve(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	sep := string(filepath.Separator)
	for hops := 0; hops < 40; hops++ {
		vol := filepath.VolumeName(p)
		parts := strings.Split(strings.TrimPrefix(p[len(vol):], sep), sep)
		cur, followed := vol+sep, false
		for i, part := range parts {
			if part == "" {
				continue
			}
			cur = filepath.Join(cur, part)
			fi, err := os.Lstat(cur)
			if err != nil {
				break // not made yet: the rest is kept as typed
			}
			if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			target, err := os.Readlink(cur)
			if err != nil {
				continue // irregular but not a link
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(cur), target)
			}
			p = filepath.Clean(filepath.Join(append([]string{target}, parts[i+1:]...)...))
			followed = true
			break
		}
		if !followed {
			return filepath.Clean(p), nil
		}
	}
	return "", errors.New("too many links in " + p)
}

// BrowseExportFolder opens the folder dialog for the export folder: at start when it is a
// folder the check accepts, otherwise in the selected hotel's folder.
func (a *App) BrowseExportFolder(start string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	a.mu.Lock()
	on, h := a.hotelsOn, a.hotel
	a.mu.Unlock()
	if on && h != nil && (strings.TrimSpace(start) == "" || a.checkExportFolder(start) != nil) {
		start = a.hotelsPath(h.Key())
	}
	return a.Browse("Export folder", start)
}
