package media

import (
	"os/exec"
	"syscall"
)

// After an Explorer launch the desktop service has no console. Keep ffprobe
// and ffmpeg from opening a console for each file during background scans.
func configureProcess(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
