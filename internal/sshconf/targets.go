package sshconf

import "path/filepath"

// AddTargets returns the files a new Host block can be added to so that ssh
// reads it for every connection: root first, then each file root includes
// from its top lines, and so on through those files, in the order ssh reads
// them. Files that cannot be edited are left out.
//
// An Include inside a Host or Match block is followed only when that block
// matches, so the hosts in such a file are reached only for some
// connections. A host added there would look like any other in the list but
// be ignored by ssh for the rest, so those files are never offered.
//
// root is normally Files[0]; it is passed in because a config that does not
// exist yet has a File only once EnsureFile has made one.
func (s *Set) AddTargets(root *File) []*File {
	if root == nil {
		return nil
	}
	byPath := map[string]*File{}
	for _, f := range s.Files {
		byPath[filepath.Clean(f.Path)] = f
	}
	seen := map[*File]bool{}
	var out []*File
	var walk func(f *File, depth int)
	walk = func(f *File, depth int) {
		if f == nil || seen[f] || depth > maxIncludeDepth {
			return
		}
		seen[f] = true
		if f.aligned {
			out = append(out, f)
		}
		if len(f.cfg.Hosts) == 0 || kindOf(f.cfg.Hosts[0]) != KindGlobal {
			return
		}
		for _, n := range f.cfg.Hosts[0].Nodes {
			inc, ok := n.(*includeNode)
			if !ok {
				continue
			}
			for _, arg := range inc.Args {
				for _, p := range expandIncludeArg(arg, userSSHDir()) {
					walk(byPath[filepath.Clean(p)], depth+1)
				}
			}
		}
	}
	walk(root, 0)
	return out
}
