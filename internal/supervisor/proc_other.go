//go:build !linux

package supervisor

import (
	"os"
	"os/exec"
)

func setPdeathsig(*exec.Cmd) {}

func terminate(p *os.Process) error {
	if p == nil {
		return errNoProcess
	}
	return p.Kill()
}
