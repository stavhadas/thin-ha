package supervisor

import (
	"os"
	"os/exec"
	"syscall"
)

func setPdeathsig(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}

func terminate(p *os.Process) error {
	if p == nil {
		return errNoProcess
	}
	return p.Signal(syscall.SIGTERM)
}
