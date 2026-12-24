//go:build !unix

package files

import "os/exec"

func killGroup(*exec.Cmd) {}

func unprivileged(*exec.Cmd, string) error { return nil }
