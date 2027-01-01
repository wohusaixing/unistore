package privileged

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"
)

type Client struct {
	Pipe    string
	Timeout time.Duration
}

func NewClient() *Client {
	pipe := PipeName
	if p := strings.TrimSpace(os.Getenv("UNISTORE_PRIVILEGED_PIPE")); p != "" {
		pipe = p
	}
	return &Client{Pipe: pipe, Timeout: 30 * time.Minute}
}

func (c *Client) Call(ctx context.Context, action string, payload any, result any) error {
	req := Request{Action: action}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		req.Payload = raw
	}
	resp, err := Call(ctx, c.Pipe, req, c.Timeout)
	if err != nil {
		return err
	}
	if err := responseError(resp); err != nil {
		return err
	}
	if result != nil && len(resp.Data) > 0 {
		return json.Unmarshal(resp.Data, result)
	}
	return nil
}

type ServiceStatus struct {
	Running  bool   `json:"running"`
	Elevated bool   `json:"elevated"`
	User     string `json:"user,omitempty"`
	Version  string `json:"version,omitempty"`
	Pipe     string `json:"pipe,omitempty"`
	Message  string `json:"message,omitempty"`
}

// Status reports whether the service is running; it never throws when the pipe is absent.
func (c *Client) Status(ctx context.Context) ServiceStatus {
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var ping PingResult
	if err := c.Call(pingCtx, "ping", nil, &ping); err != nil {
		return ServiceStatus{Running: false, Pipe: c.Pipe, Message: err.Error()}
	}
	return ServiceStatus{
		Running: true, Elevated: ping.Elevated, User: ping.User,
		Version: ping.Version, Pipe: c.Pipe,
	}
}
