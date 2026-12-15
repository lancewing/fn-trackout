package trackout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultTrimGatewaySocket = "/var/run/trim_open_gateway_apiscope.socket"

// TrimClient calls fnOS Open API from the application server only. The token is
// read from the process environment on every call and is never persisted.
type TrimClient struct {
	SocketPath string
	AppName    string
	HTTPClient *http.Client
}

func trimHTTPClient(socket string) *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		},
	}
}

// NewTrimClientFromEnv builds the server-side Open API client. It never stores
// TRIM_API_TOKEN; call() reads the current environment value each time.
func NewTrimClientFromEnv() *TrimClient {
	socket := strings.TrimSpace(os.Getenv("TRACKOUT_TRIM_SOCKET"))
	if socket == "" {
		socket = defaultTrimGatewaySocket
	}
	appName := strings.TrimSpace(os.Getenv("TRIM_APPNAME"))
	if appName == "" {
		appName = "trackout"
	}
	return &TrimClient{
		SocketPath: socket,
		AppName:    appName,
		HTTPClient: trimHTTPClient(socket),
	}
}

type trimEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func (c *TrimClient) call(ctx context.Context, req string, data any) (json.RawMessage, error) {
	if c == nil {
		return nil, fmt.Errorf("未配置 fnOS 开放 API 客户端")
	}
	token := strings.TrimSpace(os.Getenv("TRIM_API_TOKEN"))
	if token == "" {
		return nil, fmt.Errorf("TRIM_API_TOKEN 未注入，无法调用 %s", req)
	}
	body, err := json.Marshal(map[string]any{
		"reqId":   strconv.FormatInt(time.Now().UnixNano(), 10),
		"req":     req,
		"appName": c.AppName,
		"data":    data,
	})
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/api/v1/trimapp", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)

	client := c.HTTPClient
	if client == nil {
		client = trimHTTPClient(c.SocketPath)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("调用 %s 失败: %w", req, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("调用 %s 返回 HTTP %d", req, resp.StatusCode)
	}

	var envelope trimEnvelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("解析 %s 响应失败: %w", req, err)
	}
	if envelope.Code != 0 {
		return nil, fmt.Errorf("开放 API %s 失败: [%d] %s", req, envelope.Code, envelope.Msg)
	}
	return envelope.Data, nil
}

type userACLResult struct {
	Path      string `json:"path"`
	Readable  bool   `json:"readable"`
	Writable  bool   `json:"writable"`
	Deletable bool   `json:"deletable"`
}

// CheckUserACL returns readable permission by path. The fnOS API returns all
// false for missing paths or paths the application cannot inspect.
func (c *TrimClient) CheckUserACL(ctx context.Context, uid int, paths []string) (map[string]bool, error) {
	result := make(map[string]bool, len(paths))
	clean := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		clean = append(clean, path)
		result[path] = false
	}
	if len(clean) == 0 {
		return result, nil
	}

	raw, err := c.call(ctx, "trim.file.checkUserACL", map[string]any{"uid": uid, "path": clean})
	if err != nil {
		return nil, err
	}
	var items []userACLResult
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("解析 trim.file.checkUserACL 响应失败: %w", err)
	}
	for _, item := range items {
		if _, ok := result[item.Path]; ok && item.Readable {
			result[item.Path] = true
		}
	}
	return result, nil
}

// GetUserAccessibleFolders lists directory grants for one NAS user. File
// grants are intentionally absent from this API and must come from the picker.
func (c *TrimClient) GetUserAccessibleFolders(ctx context.Context, uid int) ([]string, error) {
	raw, err := c.call(ctx, "trim.file.getUserAccessibleFolders", map[string]any{"uid": uid})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("解析 trim.file.getUserAccessibleFolders 响应失败: %w", err)
	}
	return payload.Paths, nil
}
