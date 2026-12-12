//go:build !linux

package main

import (
	"os"
	"os/exec"
)

// disableEcho turns off terminal echo with stty, which macOS and the BSDs have.
func disableEcho(f *os.File) (restore func(), err error) {
	run := func(arg string) error {
		c := exec.Command("stty", arg)
		c.Stdin = f
		return c.Run()
	}
	if err := run("-echo"); err != nil {
		return nil, err
	}
	return func() { run("echo") }, nil
}
