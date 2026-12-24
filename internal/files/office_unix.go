//go:build unix

package files

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// killGroup makes a timeout kill soffice and every helper process it started.
func killGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

const nobody = 65534

// unprivileged runs cmd as nobody when we are root, handing it the work dir and nothing else.
func unprivileged(cmd *exec.Cmd, work string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	err := filepath.WalkDir(work, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, nobody, nobody)
	})
	if err != nil {
		return err
	}
	cmd.SysProcAttr.Credential = &syscall.Credential{Uid: nobody, Gid: nobody}
	return nil
}
