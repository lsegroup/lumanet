// SPDX-License-Identifier: Apache-2.0

//go:build !(native && linux)

// Package nativewin is lumanet's own window: a native top-level window that
// shows the interface with the operating system's web engine. This file is the
// build without it; build with `-tags native` on a machine that has the
// WebKitGTK development files to get the native window.
package nativewin

import "errors"

// Available reports whether this build contains the native window.
const Available = false

type Options struct {
	URL, Title string
	Width      int
	Height     int
	Icons      [][]byte // PNGs of several sizes
	// OpenExternal is called with a link that must open outside the application.
	OpenExternal func(url string)
	// OnClosed is called when the user closes the window.
	OnClosed func()
}

func Run(Options) error { return errors.New("this build has no native window") }
func Present()          {}
func EvalJS(string)     {}
func Quit()             {}
