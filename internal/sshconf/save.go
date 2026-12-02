package sshconf

import (
	"fmt"
	"os"
	"path/filepath"
)

// BackupSuffix is appended to the previous contents of a file before it is
// overwritten.
const BackupSuffix = ".capsula.bak"

// Save writes every file in the set that has unsaved changes.
//
// Each write is atomic: the new contents go to a temporary file in the same
// directory, are flushed to disk, and are then renamed over the target. A crash
// mid-save therefore leaves either the old file or the new one, never a
// half-written config — which for ~/.ssh/config could mean locking the user out
// of every host they have.
//
// Save does the whole job on the caller's goroutine. An interface that saves
// in the background uses Snapshot, Write and MarkSaved instead, so the Set is
// only ever touched on one goroutine.
func (s *Set) Save() error {
	written, err := s.Snapshot().Write()
	s.MarkSaved(written)
	return err
}

// Snapshot is the contents of a set's unsaved files, copied out so they can be
// written without touching the Set.
type Snapshot struct {
	files []fileSnapshot
}

type fileSnapshot struct {
	f    *File // identity only; never dereferenced by Write
	path string
	data []byte
}

// Snapshot copies out every file with unsaved changes. Call it on the
// goroutine that owns the Set.
func (s *Set) Snapshot() Snapshot {
	var sn Snapshot
	for _, f := range s.Files {
		if f.dirty {
			sn.files = append(sn.files, fileSnapshot{f: f, path: f.Path, data: f.Bytes()})
		}
	}
	return sn
}

// Empty reports whether there is nothing to write.
func (sn Snapshot) Empty() bool { return len(sn.files) == 0 }

// Write saves each file in the snapshot, in order, and returns the ones it
// wrote, which on error is fewer than all of them. It reads nothing but the
// snapshot, so it is safe on any goroutine.
func (sn Snapshot) Write() (Snapshot, error) {
	var done Snapshot
	for _, fs := range sn.files {
		if err := writeFile(fs.path, fs.data); err != nil {
			return done, err
		}
		done.files = append(done.files, fs)
	}
	return done, nil
}

// MarkSaved clears the unsaved mark of each file in written whose contents are
// still what was written. A file edited again while the save ran stays unsaved.
func (s *Set) MarkSaved(written Snapshot) {
	for _, fs := range written.files {
		if string(fs.f.Bytes()) == string(fs.data) {
			fs.f.dirty = false
		}
	}
}

// Save writes a single file, whether or not it is marked dirty.
func (f *File) Save() error {
	if err := writeFile(f.Path, f.Bytes()); err != nil {
		return err
	}
	f.dirty = false
	return nil
}

// writeFile replaces path with data atomically, keeping the previous contents
// at path+BackupSuffix.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	// ~/.ssh may not exist yet. ssh refuses to use a group- or world-readable
	// directory, so create it the way ssh-keygen would.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}

	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		// Keep whatever the user chose, minus any group/world write bits, which
		// ssh would reject.
		mode = st.Mode().Perm() &^ 0o022
	}

	tmp, err := os.CreateTemp(dir, ".capsula-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename has succeeded

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmpName, err)
	}

	if err := backup(path, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// backup copies the current contents of path aside before it is replaced. A
// missing original is fine — there is nothing to preserve.
func backup(path string, mode os.FileMode) error {
	prev, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read %s for backup: %w", path, err)
	}
	if err := os.WriteFile(path+BackupSuffix, prev, mode); err != nil {
		return fmt.Errorf("write backup %s: %w", path+BackupSuffix, err)
	}
	return nil
}
