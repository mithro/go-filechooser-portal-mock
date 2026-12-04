// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package filechooser

import "os/exec"

// startChild starts cmd. Outside Linux there is no parent-death signal, so a
// private bus outlives a parent that is killed without running Session.Close.
func startChild(cmd *exec.Cmd) (release func(), err error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
