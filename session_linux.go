// SPDX-License-Identifier: Apache-2.0

package filechooser

import (
	"os/exec"
	"runtime"
	"syscall"
)

// startChild starts cmd so that the kernel sends it SIGTERM if this process
// dies without cleaning up (for example when a test harness SIGKILLs it), so
// a private bus is never left behind.
//
// PR_SET_PDEATHSIG fires when the *thread* that forked the child exits, not
// the process. Go may retire threads at any time, so the child is started
// from a goroutine pinned to its own OS thread, and that goroutine is parked
// until release is called. Call release only after the child has exited.
func startChild(cmd *exec.Cmd) (release func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	started := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		// Deliberately never unlocked: the thread ends with this goroutine.
		runtime.LockOSThread()
		started <- cmd.Start()
		<-done
	}()
	if err := <-started; err != nil {
		close(done)
		return nil, err
	}
	return func() { close(done) }, nil
}
