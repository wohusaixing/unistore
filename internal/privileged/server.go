package privileged

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"unistore/internal/cleanup"
	"unistore/internal/config"
	"unistore/internal/registryclean"
)

type ServerOptions struct {
	PipeName string
	Paths    config.Paths
	Registry *registryclean.Service
	Cleanup  *cleanup.Service
}

type Server struct {
	pipeName string
	paths    config.Paths
	registry *registryclean.Service
	cleanup  *cleanup.Service

	mu      sync.Mutex
	current windows.Handle
}

func NewServer(opts ServerOptions) *Server {
	if opts.PipeName == "" {
		opts.PipeName = PipeName
	}
	if opts.Paths.Root == "" {
		opts.Paths = config.ServicePaths()
	}
	_ = opts.Paths.EnsureCreated()
	registry := opts.Registry
	if registry == nil {
		registry = registryclean.NewService(registryclean.ServiceOptions{
			Paths:      opts.Paths,
			IsElevated: func() bool { return true },
		})
	}
	cleanupSvc := opts.Cleanup
	if cleanupSvc == nil {
		cleanupSvc = cleanup.NewService(cleanup.ServiceOptions{
			Paths: opts.Paths,
			Env: func() cleanup.Environment {
				env := cleanup.CurrentEnvironment()
				env.IsElevated = true
				return env
			},
		})
	}
	return &Server{pipeName: opts.PipeName, paths: opts.Paths, registry: registry, cleanup: cleanupSvc}
}

func (s *Server) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		h, err := s.createPipe()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		s.mu.Lock()
		s.current = h
		s.mu.Unlock()

		err = windows.ConnectNamedPipe(h, nil)
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			s.closeHandle(h)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}

		f := os.NewFile(uintptr(h), "unistore-pipe")
		s.serveOne(f)
		_ = f.Close()
		s.mu.Lock()
		if s.current == h {
			s.current = 0
		}
		s.mu.Unlock()
	}
}

// Close unblocks a pending ConnectNamedPipe when the service is stopping.
func (s *Server) Close() {
	s.mu.Lock()
	h := s.current
	s.current = 0
	s.mu.Unlock()
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

func (s *Server) closeHandle(h windows.Handle) {
	s.mu.Lock()
	if s.current == h {
		s.current = 0
	}
	s.mu.Unlock()
	_ = windows.CloseHandle(h)
}

func (s *Server) serveOne(f *os.File) {
	dec := json.NewDecoder(bufio.NewReader(f))
	var req Request
	if err := dec.Decode(&req); err != nil {
		return
	}
	resp := s.Handle(req)
	_ = json.NewEncoder(f).Encode(resp)
}

// Handle dispatches one request. It is exported for tests that exercise the protocol without a pipe.
func (s *Server) Handle(req Request) Response {
	switch req.Action {
	case "ping":
		return okResponse(PingResult{Service: ServiceName, Elevated: true, User: os.Getenv("USERNAME"), PID: os.Getpid(), Version: Version})
	case "registry_scan":
		var p RegistryScanRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		result, err := s.registry.Scan(registryclean.ScanRequest{Categories: p.Categories})
		if err != nil {
			return errorResponse("REGISTRY_SCAN_FAILED", err.Error())
		}
		return okResponse(result)
	case "registry_execute":
		var p RegistryExecuteRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		result, err := s.registry.Execute(p.ScanID, p.ItemIDs)
		if err != nil {
			return errorResponse("REGISTRY_EXECUTE_FAILED", err.Error())
		}
		return okResponse(result)
	case "registry_backups":
		backups, err := s.registry.ListBackups()
		if err != nil {
			return errorResponse("REGISTRY_BACKUP_LIST_FAILED", err.Error())
		}
		return okResponse(backups)
	case "registry_restore":
		var p RegistryRestoreRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		result, err := s.registry.Restore(p.BackupID)
		if err != nil {
			return errorResponse("REGISTRY_RESTORE_FAILED", err.Error())
		}
		return okResponse(result)
	case "residual_registry_delete":
		var p ResidualRegistryDeleteRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		p.Hive = strings.ToUpper(strings.TrimSpace(p.Hive))
		p.Kind = strings.ToLower(strings.TrimSpace(p.Kind))
		p.KeyPath = strings.Trim(strings.TrimSpace(p.KeyPath), `\`)
		if p.Hive != "HKCU" && p.Hive != "HKLM" {
			return errorResponse("INVALID_ARGUMENT", "hive must be HKCU or HKLM")
		}
		if p.KeyPath == "" {
			return errorResponse("INVALID_ARGUMENT", "keyPath is required")
		}
		if p.Kind == "" {
			if p.ValueName != "" {
				p.Kind = "value"
			} else {
				p.Kind = "key"
			}
		}
		var backupID string
		var err error
		switch p.Kind {
		case "key":
			backupID, err = s.registry.BackupAndDeleteKey(p.Hive, p.KeyPath)
		case "value":
			backupID, err = s.registry.BackupAndDeleteValue(p.Hive, p.KeyPath, p.ValueName)
		default:
			return errorResponse("INVALID_ARGUMENT", "kind must be key or value")
		}
		if err != nil {
			return errorResponse("RESIDUAL_REGISTRY_DELETE_FAILED", err.Error())
		}
		return okResponse(ResidualRegistryDeleteResult{BackupID: backupID, Hive: p.Hive, KeyPath: p.KeyPath, Kind: p.Kind, ValueName: p.ValueName})
	case "residual_registry_restore":
		var p RegistryRestoreRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		if strings.TrimSpace(p.BackupID) == "" {
			return errorResponse("INVALID_ARGUMENT", "backupId is required")
		}
		result, err := s.registry.Restore(p.BackupID)
		if err != nil {
			return errorResponse("RESIDUAL_REGISTRY_RESTORE_FAILED", err.Error())
		}
		return okResponse(result)
	case "residual_registry_backups":
		backups, err := s.registry.ListBackups()
		if err != nil {
			return errorResponse("RESIDUAL_REGISTRY_BACKUP_LIST_FAILED", err.Error())
		}
		return okResponse(backups)
	case "cleanup_scan":
		var p CleanupScanRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		// The service only cleans machine-level system locations; arbitrary roots are never accepted.
		result, err := s.cleanup.Scan(cleanup.ScanRequest{Categories: []string{"system"}, MinAgeDays: p.MinAgeDays})
		if err != nil {
			return errorResponse("CLEANUP_SCAN_FAILED", err.Error())
		}
		return okResponse(result)
	case "cleanup_execute":
		var p CleanupExecuteRequest
		if err := decodePayload(req.Payload, &p); err != nil {
			return errorResponse("INVALID_ARGUMENT", err.Error())
		}
		result, err := s.cleanup.Execute(p.ScanID, p.ItemIDs, p.Mode)
		if err != nil {
			return errorResponse("CLEANUP_EXECUTE_FAILED", err.Error())
		}
		return okResponse(result)
	default:
		return errorResponse("UNKNOWN_ACTION", "unknown privileged action: "+req.Action)
	}
}

func decodePayload(raw json.RawMessage, target any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("invalid payload: %w", err)
	}
	return nil
}

func okResponse(data any) Response {
	raw, err := json.Marshal(data)
	if err != nil {
		return errorResponse("MARSHAL_FAILED", err.Error())
	}
	return Response{OK: true, Data: raw}
}

func errorResponse(code, message string) Response {
	return Response{OK: false, Error: &Error{Code: code, Message: message}}
}

func (s *Server) createPipe() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(s.pipeName)
	if err != nil {
		return 0, err
	}
	var sa *windows.SecurityAttributes
	if sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;IU)"); err == nil {
		sa = &windows.SecurityAttributes{SecurityDescriptor: sd}
	}
	// PIPE_REJECT_REMOTE_CLIENTS = 0x00000008
	return windows.CreateNamedPipe(
		name,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|0x00000008,
		1,
		64*1024,
		64*1024,
		0,
		sa,
	)
}
