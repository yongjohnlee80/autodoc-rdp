package rdp

import "syscall"

// tcpConnDropTime is TCP_RXT_CONNDROPTIME, in seconds, which package syscall does not name.
const tcpConnDropTime = 0x80

// giveUp has the system give a connection up once what was sent has not been acknowledged for silentWait.
//
// NOTE: not tried on a Mac.
func giveUp(fd uintptr) error {
	return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpConnDropTime, int(silentWait.Seconds()))
}
