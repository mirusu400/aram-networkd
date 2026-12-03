//go:build linux || darwin

package desktop

import "os/exec"

func hideChildWindow(*exec.Cmd) {}
