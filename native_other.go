//go:build !windows

package main

import "errors"

// startGUI: ITZBINAR's window is Windows' own; elsewhere the console menu does everything.
func (p paths) startGUI() error { return errors.New("the window needs Windows") }

func (p paths) otherWindow() bool { return false }

func (p paths) screenshots(string) error { return errors.New("the window needs Windows") }
