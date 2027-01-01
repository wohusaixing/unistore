package privileged

import (
	"context"

	"golang.org/x/sys/windows/svc"

	"unistore/internal/config"
)

func DefaultServicePaths() config.Paths { return config.ServicePaths() }

type serviceHandler struct {
	server *Server
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_ = Serve(ctx, h.server, PipeName)
	}()
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for request := range requests {
		switch request.Cmd {
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			cancel()
			return false, 0
		}
	}
	return false, 0
}

// RunService is the SCM entry point: unistore.exe service run
func RunService() error {
	return svc.Run(ServiceName, &serviceHandler{server: NewServer(ServerOptions{Paths: DefaultServicePaths()})})
}

// RunDebug runs the same pipe server in this process, for local testing without SCM.
func RunDebug(ctx context.Context) error {
	return Serve(ctx, NewServer(ServerOptions{Paths: DefaultServicePaths()}), PipeName)
}
