package rdp

import "syscall"

// tcpUserTimeout is TCP_USER_TIMEOUT, which package syscall does not name.
const tcpUserTimeout = 0x12

// giveUp has the system give a connection up once what was sent has not been acknowledged for silentWait.
//
// NOTE: keepAlive alone does not do: Linux sends no probes while something sent is unacknowledged, and one key
// after the line went silent is enough for that. It would then go on sending for about 15 minutes.
func giveUp(fd uintptr) error {
	return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout, int(silentWait.Milliseconds()))
}
