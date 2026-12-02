package mcpclient

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ServerConfig mirrors standard mcpServers entries in ~/.gemini/config/mcp_config.json & ~/.omp/agent/mcp.json.
type ServerConfig struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"-"`
	URL     string            `json:"url,omitempty"`
	Source  string            `json:"source,omitempty"`
}

// RemoteTool describes a tool discovered from an external MCP server.
type RemoteTool struct {
	Server      string         `json:"server"`
	Name        string         `json:"name"`
	FullName    string         `json:"full_name"` // mcp__<server>__<tool>
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema,omitempty"`
}

// Bridge discovers user MCP servers and proxies tools/list & tools/call for direct Go agents.
type Bridge struct {
	mu      sync.Mutex
	servers map[string]ServerConfig
	tools   []RemoteTool
}

func NewBridge() *Bridge {
	b := &Bridge{servers: make(map[string]ServerConfig)}
	b.DiscoverConfigs()
	return b
}

// DiscoverConfigs loads stdio MCP server entries from Antigravity, omp, and Claude configs (skipping self-recursion).
func (b *Bridge) DiscoverConfigs() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	paths := []struct {
		src, path string
	}{
		{"agy", filepath.Join(home, ".gemini", "config", "mcp_config.json")},
		{"omp", filepath.Join(home, ".omp", "agent", "mcp.json")},
		{"claude", filepath.Join(home, ".claude.json")},
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range paths {
		raw, err := os.ReadFile(p.path)
		if err != nil {
			continue
		}
		var doc struct {
			MCPServers map[string]struct {
				Command string            `json:"command"`
				Args    []string          `json:"args"`
				Env     map[string]string `json:"env"`
				URL     string            `json:"url"`
			} `json:"mcpServers"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for name, cfg := range doc.MCPServers {
			// Skip self to prevent recursion
			if name == "deepmode-studio" || strings.Contains(strings.ToLower(cfg.Command), "dmb-studio") {
				continue
			}
			if cfg.Command == "" {
				continue
			}
			if _, exists := b.servers[name]; !exists {
				b.servers[name] = ServerConfig{
					Name:    name,
					Command: cfg.Command,
					Args:    cfg.Args,
					Env:     cfg.Env,
					URL:     cfg.URL,
					Source:  p.src,
				}
			}
		}
	}
}

func (b *Bridge) ListServers() []ServerConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]ServerConfig, 0, len(b.servers))
	for _, s := range b.servers {
		out = append(out, s)
	}
	return out
}

func (b *Bridge) RegisterServer(cfg ServerConfig) {
	b.mu.Lock()
	b.servers[cfg.Name] = cfg
	b.mu.Unlock()
}

// ListServerTools spawns one stdio MCP server briefly, runs initialize + tools/list, and returns its tools.
func (b *Bridge) ListServerTools(ctx context.Context, serverName string) ([]RemoteTool, error) {
	b.mu.Lock()
	cfg, ok := b.servers[serverName]
	b.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("mcp server %q not configured", serverName)
	}
	resp, err := stdioCall(ctx, cfg, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	raw, _ := json.Marshal(resp)
	_ = json.Unmarshal(raw, &parsed)
	out := make([]RemoteTool, 0, len(parsed.Tools))
	for _, t := range parsed.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, RemoteTool{
			Server:      serverName,
			Name:        t.Name,
			FullName:    fmt.Sprintf("mcp__%s__%s", serverName, t.Name),
			Description: t.Description,
			InputSchema: schema,
		})
	}
	return out, nil
}

// CallTool invokes a tool on an external stdio MCP server and returns its text output.
func (b *Bridge) CallTool(ctx context.Context, serverName, toolName string, args map[string]any) (string, error) {
	b.mu.Lock()
	cfg, ok := b.servers[serverName]
	b.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("mcp server %q not configured", serverName)
	}
	res, err := stdioCall(ctx, cfg, "tools/call", map[string]any{"name": toolName, "arguments": args})
	if err != nil {
		return "", err
	}
	raw, _ := json.MarshalIndent(res, "", "  ")
	return string(raw), nil
}

func stdioCall(ctx context.Context, cfg ServerConfig, method string, params any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, cfg.Command, cfg.Args...)
	env := os.Environ()
	for k, v := range cfg.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start mcp %s: %w", cfg.Name, err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	writeJSON := func(payload map[string]any) error {
		b, _ := json.Marshal(payload)
		_, err := io.WriteString(stdin, string(b)+"\n")
		return err
	}
	if err := writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-11-25",
			"clientInfo":      map[string]any{"name": "deepmode-studio", "version": "0.12.0"},
			"capabilities":    map[string]any{},
		},
	}); err != nil {
		return nil, err
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	initialized := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var msg struct {
			ID     any            `json:"id"`
			Result any            `json:"result"`
			Error  map[string]any `json:"error"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if !initialized && fmt.Sprint(msg.ID) == "1" {
			if msg.Error != nil {
				return nil, fmt.Errorf("mcp %s initialize error: %v", cfg.Name, msg.Error["message"])
			}
			initialized = true
			_ = writeJSON(map[string]any{
				"jsonrpc": "2.0",
				"method":  "notifications/initialized",
				"params":  map[string]any{},
			})
			if err := writeJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      2,
				"method":  method,
				"params":  params,
			}); err != nil {
				return nil, err
			}
			continue
		}
		if fmt.Sprint(msg.ID) == "2" {
			if msg.Error != nil {
				return nil, fmt.Errorf("mcp %s error: %v", cfg.Name, msg.Error["message"])
			}
			return msg.Result, nil
		}
	}
	return nil, fmt.Errorf("mcp %s closed before responding to %s", cfg.Name, method)
}
