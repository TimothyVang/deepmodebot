package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Sandbox represents a Tier-1 Git Worktree or Tier-2 Docker/Podman sandbox (LangSmith Sandbox v2 compatible).
type Sandbox struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Tier        string            `json:"tier"` // "worktree" | "docker" | "ssh" | "local"
	ThreadID    string            `json:"thread_id,omitempty"`
	RepoRoot    string            `json:"repo_root,omitempty"`
	RootPath    string            `json:"root_path"`
	SSHHost     string            `json:"ssh_host,omitempty"`
	BaseCommit  string            `json:"base_commit,omitempty"`
	ContainerID string            `json:"container_id,omitempty"`
	Status      string            `json:"status"`
	ProxyPort   int               `json:"proxy_port,omitempty"`
	CreatedAt   string            `json:"created_at"`
	Headers     map[string]string `json:"-"` // host-side secret proxy headers (never exposed to container)

	proxySrv *http.Server
}

type ExecResult struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Success  bool   `json:"success"`
}

// Manager creates, executes in, diffs, and cleans up isolated sandboxes + host-side secret proxies.
type Manager struct {
	WorktreesDir string
	mu           sync.Mutex
	boxes        map[string]*Sandbox
}

func NewManager(worktreesDir string) *Manager {
	return &Manager{
		WorktreesDir: worktreesDir,
		boxes:        make(map[string]*Sandbox),
	}
}

func (m *Manager) List() []*Sandbox {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Sandbox, 0, len(m.boxes))
	for _, b := range m.boxes {
		out = append(out, b)
	}
	return out
}

func (m *Manager) Get(name string) (*Sandbox, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.boxes[name]
	return b, ok
}

// Create provisions either a Tier-1 Git Worktree sandbox (default, instant) or Tier-2 Docker container.
func (m *Manager) Create(ctx context.Context, name, tier, repoRoot, threadID string, proxyRules map[string]map[string]string) (*Sandbox, error) {
	if name == "" {
		name = "dmb-" + uuid.NewString()[:8]
	}
	if tier == "" {
		tier = "worktree"
	}
	m.mu.Lock()
	if existing, ok := m.boxes[name]; ok {
		m.mu.Unlock()
		return existing, nil
	}
	m.mu.Unlock()

	sb := &Sandbox{
		ID:        uuid.NewString(),
		Name:      name,
		Tier:      tier,
		ThreadID:  threadID,
		RepoRoot:  repoRoot,
		Status:    "running",
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}

	switch tier {
	case "worktree":
		if repoRoot != "" && isGitRepo(repoRoot) {
			wtDir := filepath.Join(m.WorktreesDir, name)
			_ = os.MkdirAll(filepath.Dir(wtDir), 0o755)
			base := gitHead(repoRoot)
			sb.BaseCommit = base
			if _, err := os.Stat(wtDir); err != nil {
				cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "add", "--detach", wtDir, "HEAD")
				if out, err := cmd.CombinedOutput(); err != nil {
					// Fallback to repoRoot directly if worktree cannot be created.
					sb.RootPath = repoRoot
					sb.Tier = "local"
					_ = out
				} else {
					sb.RootPath = wtDir
				}
			} else {
				sb.RootPath = wtDir
			}
		} else {
			dir := filepath.Join(m.WorktreesDir, name)
			_ = os.MkdirAll(dir, 0o755)
			sb.RootPath = dir
		}
	case "docker":
		if _, err := exec.LookPath("docker"); err != nil {
			return nil, fmt.Errorf("docker not found on PATH for Tier-2 sandbox")
		}
		wsDir := filepath.Join(m.WorktreesDir, name)
		_ = os.MkdirAll(wsDir, 0o755)
		sb.RootPath = wsDir
		args := []string{"run", "-d", "--rm", "--name", "dmb-sb-" + name, "-v", wsDir + ":/workspace", "-w", "/workspace"}
		if len(proxyRules) > 0 {
			port, srv, err := startSecretProxy(proxyRules)
			if err == nil {
				sb.ProxyPort = port
				sb.proxySrv = srv
				args = append(args, "-e", fmt.Sprintf("HTTP_PROXY=http://host.docker.internal:%d", port))
			}
		}
		args = append(args, "python:3.12-slim", "sleep", "3600")
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			if sb.proxySrv != nil {
				_ = sb.proxySrv.Close()
			}
			return nil, fmt.Errorf("docker run failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		sb.ContainerID = strings.TrimSpace(string(out))
	case "ssh":
		// Tier-3 Remote SSH / Tailscale offload (e.g. DGX Spark GB10 or remote Linux/GPU builder).
		// repoRoot format: "user@host:/remote/dir" or "host" (default remote dir ~/dmb-sandboxes/<name>).
		host := repoRoot
		remoteDir := "/tmp/dmb-sandboxes/" + name
		if host == "" {
			host = os.Getenv("DMB_SSH_SANDBOX_HOST")
		}
		if host == "" {
			return nil, fmt.Errorf("ssh tier requires repo_root/ssh_host (e.g. spark-10686.tail48ade4.ts.net or user@host:/dir)")
		}
		if idx := strings.Index(host, ":"); idx > 0 {
			remoteDir = host[idx+1:]
			host = host[:idx]
		}
		sb.SSHHost = host
		sb.RootPath = remoteDir
		// Ensure remote working directory exists (non-fatal if offline during unit tests).
		_ = exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", host, "mkdir -p "+shellQuote(remoteDir)).Run()
	default:
		if repoRoot != "" {
			sb.RootPath = repoRoot
			sb.BaseCommit = gitHead(repoRoot)
		} else {
			dir := filepath.Join(m.WorktreesDir, name)
			_ = os.MkdirAll(dir, 0o755)
			sb.RootPath = dir
		}
	}

	if len(proxyRules) > 0 && sb.proxySrv == nil {
		if port, srv, err := startSecretProxy(proxyRules); err == nil {
			sb.ProxyPort = port
			sb.proxySrv = srv
		}
	}

	m.mu.Lock()
	m.boxes[name] = sb
	m.mu.Unlock()
	return sb, nil
}

// Execute runs a shell command inside the sandbox.
func (m *Manager) Execute(ctx context.Context, name, command string, timeout time.Duration) (*ExecResult, error) {
	sb, ok := m.Get(name)
	if !ok {
		return nil, fmt.Errorf("sandbox %q not found", name)
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if sb.Tier == "ssh" && sb.SSHHost != "" {
		remoteCmd := fmt.Sprintf("mkdir -p %s && cd %s && %s", shellQuote(sb.RootPath), shellQuote(sb.RootPath), command)
		cmd = exec.CommandContext(cctx, "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", sb.SSHHost, remoteCmd)
	} else if sb.Tier == "docker" && sb.ContainerID != "" {
		cmd = exec.CommandContext(cctx, "docker", "exec", sb.ContainerID, "sh", "-c", command)
	} else if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, "cmd", "/C", command)
		cmd.Dir = sb.RootPath
	} else {
		cmd = exec.CommandContext(cctx, "sh", "-c", command)
		cmd.Dir = sb.RootPath
	}
	if sb.ProxyPort > 0 {
		cmd.Env = append(os.Environ(), fmt.Sprintf("DMB_SECRET_PROXY=http://127.0.0.1:%d", sb.ProxyPort))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	return &ExecResult{
		ExitCode: code,
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Success:  code == 0,
	}, nil
}

// CheckpointCommit records a snapshot commit inside a worktree sandbox for time-travel forking.
func (m *Manager) CheckpointCommit(ctx context.Context, rootPath, message string) string {
	if rootPath == "" || !isGitRepo(rootPath) {
		return ""
	}
	_ = exec.CommandContext(ctx, "git", "-C", rootPath, "add", "-A").Run()
	_ = exec.CommandContext(ctx, "git", "-C", rootPath, "-c", "user.name=deepmode-studio", "-c", "user.email=studio@localhost", "commit", "-m", message, "--allow-empty").Run()
	return gitHead(rootPath)
}

// Diff returns the git diff of a sandbox relative to its base commit.
func (m *Manager) Diff(ctx context.Context, rootPath, baseCommit string) string {
	if rootPath == "" || !isGitRepo(rootPath) {
		return ""
	}
	args := []string{"-C", rootPath, "diff"}
	if baseCommit != "" {
		args = append(args, baseCommit)
	}
	out, _ := exec.CommandContext(ctx, "git", args...).CombinedOutput()
	return string(out)
}

// Delete removes a sandbox, stops any Docker container, and shuts down its secret proxy.
func (m *Manager) Delete(ctx context.Context, name string) error {
	m.mu.Lock()
	sb, ok := m.boxes[name]
	if ok {
		delete(m.boxes, name)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	if sb.proxySrv != nil {
		_ = sb.proxySrv.Close()
	}
	if sb.Tier == "docker" && sb.ContainerID != "" {
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", sb.ContainerID).Run()
	}
	if sb.Tier == "worktree" && sb.RepoRoot != "" && sb.RootPath != "" && sb.RootPath != sb.RepoRoot {
		_ = exec.CommandContext(ctx, "git", "-C", sb.RepoRoot, "worktree", "remove", "--force", sb.RootPath).Run()
	}
	return nil
}

// startSecretProxy starts a host-side HTTP proxy that injects auth headers for allowed hosts without exposing keys inside sandboxes.
func startSecretProxy(hostHeaders map[string]map[string]string) (int, *http.Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	client := &http.Client{Timeout: 60 * time.Second}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			target := r.Header.Get("X-DMB-Target-URL")
			if target == "" && r.URL.IsAbs() {
				target = r.URL.String()
			}
			if target == "" {
				http.Error(w, "missing target URL", http.StatusBadRequest)
				return
			}
			outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for k, vals := range r.Header {
				if strings.EqualFold(k, "X-DMB-Target-URL") || strings.EqualFold(k, "Host") {
					continue
				}
				for _, v := range vals {
					outReq.Header.Add(k, v)
				}
			}
			if hdrs, ok := hostHeaders[outReq.URL.Hostname()]; ok {
				for hk, hv := range hdrs {
					outReq.Header.Set(hk, hv)
				}
			}
			resp, err := client.Do(outReq)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().(*net.TCPAddr).Port, srv, nil
}

func isGitRepo(dir string) bool {
	if dir == "" {
		return false
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func gitHead(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
