//go:build unix

package yeelight

import (
	"net"
	"syscall"
)

// setMulticastIF makes multicast sent on c leave through the interface
// that has ip.
func setMulticastIF(c *net.UDPConn, ip net.IP) error {
	rc, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var a [4]byte
	copy(a[:], ip.To4())
	var serr error
	if err := rc.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInet4Addr(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, a)
	}); err != nil {
		return err
	}
	return serr
}
