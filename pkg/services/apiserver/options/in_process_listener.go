package options

import (
	"net"
	"sync"

	genericapiserver "k8s.io/apiserver/pkg/server"
)

// EnsureInProcessListener gives a server without secure serving the listener
// shutdown signals that Kubernetes waits for. Call it before PrepareRun when
// Grafana owns the HTTP transport.
func EnsureInProcessListener(server *genericapiserver.GenericAPIServer) {
	if server.SecureServingInfo == nil {
		server.SecureServingInfo = &genericapiserver.SecureServingInfo{
			Listener: &inProcessListener{closed: make(chan struct{})},
		}
	}
}

type inProcessListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *inProcessListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *inProcessListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *inProcessListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
}
