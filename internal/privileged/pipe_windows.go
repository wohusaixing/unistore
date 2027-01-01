package privileged

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Serve accepts one request per client on a local named pipe. The pipe ACL grants SYSTEM,
// Administrators and interactive users; the service performs only allowlisted actions.
func Serve(ctx context.Context, srv *Server, pipeName string) error {
	if pipeName == "" {
		pipeName = PipeName
	}
	sa := pipeSecurityAttributes()
	for {
		if ctx.Err() != nil {
			return nil
		}
		name, err := windows.UTF16PtrFromString(pipeName)
		if err != nil {
			return err
		}
		h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, 0, 1, 64*1024, 64*1024, 0, sa)
		if err != nil {
			return fmt.Errorf("创建命名管道失败: %w", err)
		}
		err = windows.ConnectNamedPipe(h, nil)
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			_ = windows.CloseHandle(h)
			if ctx.Err() != nil {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		f := os.NewFile(uintptr(h), "unistore-privileged-pipe")
		handleClient(f, srv)
		_ = f.Close()
	}
}

func handleClient(f *os.File, srv *Server) {
	decoder := json.NewDecoder(bufio.NewReader(io.LimitReader(f, 4<<20)))
	var req Request
	if err := decoder.Decode(&req); err != nil {
		return
	}
	resp := srv.Handle(req)
	_ = json.NewEncoder(f).Encode(resp)
}

func pipeSecurityAttributes() *windows.SecurityAttributes {
	sd, err := windows.SecurityDescriptorFromString("D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;IU)")
	if err != nil {
		return nil
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
}

// Call sends one request to the service. It never falls back to an unprivileged path.
func Call(ctx context.Context, pipeName string, req Request, timeout time.Duration) (Response, error) {
	if pipeName == "" {
		pipeName = PipeName
	}
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	name, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return Response{}, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return Response{}, fmt.Errorf("管理员服务未运行或不可访问（需先一次性安装 UniStorePrivileged）：%w", err)
	}
	f := os.NewFile(uintptr(h), "unistore-privileged-pipe")
	defer f.Close()

	type outcome struct {
		resp Response
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		if err := json.NewEncoder(f).Encode(req); err != nil {
			done <- outcome{err: err}
			return
		}
		var resp Response
		if err := json.NewDecoder(bufio.NewReader(io.LimitReader(f, 8<<20))).Decode(&resp); err != nil {
			done <- outcome{err: err}
			return
		}
		done <- outcome{resp: resp}
	}()

	select {
	case <-ctx.Done():
		return Response{}, ctx.Err()
	case <-time.After(timeout):
		_ = f.Close()
		return Response{}, fmt.Errorf("等待管理员服务响应超时")
	case out := <-done:
		return out.resp, out.err
	}
}
