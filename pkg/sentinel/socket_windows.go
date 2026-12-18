//go:build windows

package sentinel

import (
	"fmt"
	"net"
)

func listenSecureUnixSocket(sockPath string) (net.Listener, func(), error) {
	return nil, func() {}, fmt.Errorf("unix domain sockets are not supported on windows (%s)", sockPath)
}
