package persist

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/model"
	toml "github.com/pelletier/go-toml/v2"
)

// historyDirName is the folder inside the layouts directory that holds the
// history, with one subfolder per layout. List ignores folders, so nothing in
// it shows up as a layout.
const historyDirName = "history"

// historyTimeFormat names each history file after the moment its version was
// saved, in UTC. The names sort by date, and the milliseconds keep two saves
// of the same second apart.
const historyTimeFormat = "20060102T150405.000Z"

// historyMinFiles is how many files of a layout stay however old they are, so
// coming back after two weeks away does not start by deleting everything.
const historyMinFiles = 20

// historyFile is one saved version found in a history folder.
type historyFile struct {
	path    string
	savedAt time.Time
}

// historyDir returns the folder that holds the history of a layout.
func (s *FileStore) historyDir(name string) string {
	return filepath.Join(s.Dir, historyDirName, name)
}

// KeepHistory copies the current file of a layout to its history when next,
// the layout about to replace it, would lose something. Call it before Save.
// Changes that lose nothing, such as another selected workspace or a new
// title on the same one, leave the history alone: `crex watch` sees them all
// day long.
func (s *FileStore) KeepHistory(name string, next *model.Layout) error {
	if err := validateName(name); err != nil {
		return err
	}

	current, err := os.ReadFile(s.Path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read current file: %w", err)
	}

	nextData, err := toml.Marshal(next)
	if err != nil {
		return fmt.Errorf("marshal layout: %w", err)
	}
	if !historyContentChanged(current, nextData) {
		return nil
	}

	savedAt, err := s.savedAt(name, current)
	if err != nil {
		return err
	}

	folder := s.historyDir(name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return fmt.Errorf("create history folder: %w", err)
	}

	fileName := savedAt.UTC().Format(historyTimeFormat) + ".toml"
	return writeFileAtomic(filepath.Join(folder, fileName), current)
}

// savedAt returns when the current file of a layout was saved. A file without
// that date, or one that does not parse, gives its modification time.
func (s *FileStore) savedAt(name string, data []byte) (time.Time, error) {
	var layout model.Layout
	if toml.Unmarshal(data, &layout) == nil && !layout.SavedAt.IsZero() {
		return layout.SavedAt, nil
	}

	info, err := os.Stat(s.Path(name))
	if err != nil {
		return time.Time{}, fmt.Errorf("stat current file: %w", err)
	}

	return info.ModTime(), nil
}

// historyContentChanged reports whether two layout files differ in something
// worth a history file. A file that does not parse counts as changed, as in
// contentChanged.
func historyContentChanged(oldData, newData []byte) bool {
	oldContent, err := historyContent(oldData)
	if err != nil {
		return true
	}

	newContent, err := historyContent(newData)
	if err != nil {
		return true
	}

	return !bytes.Equal(oldContent, newContent)
}

// historyContent returns the TOML of a layout without what changes by just
// using the terminal: which workspace is selected, where the focus is, the
// size of the splits and whether a group is folded.
func historyContent(data []byte) ([]byte, error) {
	var layout model.Layout
	if err := toml.Unmarshal(data, &layout); err != nil {
		return nil, err
	}

	layout.SavedAt = time.Time{}
	layout.Revision = 0
	layout.Description = ""

	for index := range layout.Groups {
		layout.Groups[index].Collapsed = false
	}

	for index := range layout.Workspaces {
		workspace := &layout.Workspaces[index]
		workspace.Active = false
		clearPaneView(workspace.Panes)

		// Titles follow the running program, so the id says better whether
		// this is the same workspace. Without one the title has to do.
		if workspace.ID != "" {
			workspace.Title = ""
		} else {
			workspace.Title = model.TrimStatusIcon(workspace.Title)
		}
	}

	return toml.Marshal(&layout)
}

// clearPaneView clears the focus and the split sizes of panes and their tabs.
func clearPaneView(panes []model.Pane) {
	for paneIndex := range panes {
		pane := &panes[paneIndex]
		pane.Focus = false
		pane.SplitRatio = 0

		for tabIndex := range pane.Surfaces {
			pane.Surfaces[tabIndex].Focus = false
		}
	}
}

// Versions returns every saved version of a layout, oldest first: its
// history, the previous version next to it and the current file. Files that
// cannot be read are skipped, because one damaged copy should not hide the
// good ones. A layout crex has never saved has no versions.
func (s *FileStore) Versions(name string) ([]*model.Layout, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}

	files, err := historyFilesIn(s.historyDir(name))
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(files)+2)
	for _, file := range files {
		paths = append(paths, file.path)
	}
	paths = append(paths, s.PreviousPath(name), s.Path(name))

	var versions []*model.Layout
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}

		layout := &model.Layout{}
		if toml.Unmarshal(data, layout) != nil {
			continue
		}
		versions = append(versions, layout)
	}

	// The previous version is usually in the history too, and its place in
	// time is not always just before the current file.
	sort.SliceStable(versions, func(left, right int) bool {
		return versions[left].SavedAt.Before(versions[right].SavedAt)
	})

	return versions, nil
}

// historyFilesIn lists the versions in a history folder, oldest first. Files
// crex did not name are left out, so pruning never touches them. A missing
// folder has no files.
func historyFilesIn(folder string) ([]historyFile, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history folder: %w", err)
	}

	var files []historyFile
	for _, entry := range entries {
		baseName, isTOML := strings.CutSuffix(entry.Name(), ".toml")
		if entry.IsDir() || !isTOML {
			continue
		}

		savedAt, err := time.Parse(historyTimeFormat, baseName)
		if err != nil {
			continue
		}
		files = append(files, historyFile{
			path:    filepath.Join(folder, entry.Name()),
			savedAt: savedAt,
		})
	}

	sort.Slice(files, func(left, right int) bool {
		return files[left].savedAt.Before(files[right].savedAt)
	})

	return files, nil
}

// PruneHistory deletes the history files saved before the given time, in the
// history of every layout. The newest historyMinFiles of a layout stay
// anyway, unless the layout itself was deleted: then nothing would ever clean
// them up.
func (s *FileStore) PruneHistory(before time.Time) error {
	root := filepath.Join(s.Dir, historyDirName)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read history: %w", err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := s.pruneLayoutHistory(entry.Name(), before); err != nil {
			return fmt.Errorf("prune history of %q: %w", entry.Name(), err)
		}
	}

	return nil
}

// pruneLayoutHistory applies PruneHistory to one layout.
func (s *FileStore) pruneLayoutHistory(name string, before time.Time) error {
	folder := s.historyDir(name)
	files, err := historyFilesIn(folder)
	if err != nil {
		return err
	}

	candidates := files
	layoutExists := s.Exists(name)
	if layoutExists {
		candidates = files[:max(0, len(files)-historyMinFiles)]
	}

	for _, file := range candidates {
		if !file.savedAt.Before(before) {
			break
		}
		if err := os.Remove(file.path); err != nil {
			return err
		}
	}

	// Remove refuses a folder that still has files, which is what we want.
	if !layoutExists {
		_ = os.Remove(folder)
	}

	return nil
}

// moveHistory gives the history of oldName to newName. An earlier layout
// called newName may have left its own history, so files move one by one.
func (s *FileStore) moveHistory(oldName, newName string) error {
	files, err := historyFilesIn(s.historyDir(oldName))
	if err != nil || len(files) == 0 {
		return err
	}

	target := s.historyDir(newName)
	if err := os.MkdirAll(target, 0o700); err != nil {
		return fmt.Errorf("create history folder: %w", err)
	}

	for _, file := range files {
		if err := os.Rename(file.path, filepath.Join(target, filepath.Base(file.path))); err != nil {
			return err
		}
	}

	// A file crex did not write keeps the old folder there, and that is fine.
	_ = os.Remove(s.historyDir(oldName))

	return nil
}
