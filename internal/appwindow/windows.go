// SPDX-License-Identifier: Apache-2.0

//go:build windows

package appwindow

import "os/exec"

func prepare(cmd *exec.Cmd) {}

func killTree(cmd *exec.Cmd) { cmd.Process.Kill() }
