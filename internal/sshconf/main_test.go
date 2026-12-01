package sshconf

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points $HOME at an empty directory for the whole package.
//
// A relative Include resolves against ~/.ssh, so fixtures such as root.conf
// and messy.conf would otherwise read whatever the developer or CI runner has
// in its real ~/.ssh, and pass or fail by machine. Tests that need included
// files set up their own home with fakeSSHDir.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "capsula-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
