package mihomo

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// Controller abstracts local Mihomo lifecycle for easy testing.
type Controller interface {
	Start(ctx context.Context, configPath string) error
	Stop() error
	Running() bool
	WaitReady(ctx context.Context) error
}

type Manager struct {
	BinaryPath string
	MixedPort  int
	ProxyUser  string

	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

func NewManager(binaryPath string, mixedPort int, proxyUser string) *Manager {
	return &Manager{
		BinaryPath: binaryPath,
		MixedPort:  mixedPort,
		ProxyUser:  proxyUser,
	}
}

func (m *Manager) Start(ctx context.Context, configPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cmd != nil && m.cmd.Process != nil {
		select {
		case <-m.done:
			m.cmd = nil
		default:
			return nil
		}
	}

	if _, err := os.Stat(m.BinaryPath); err != nil {
		return fmt.Errorf("mihomo binary not found at %s: %w", m.BinaryPath, err)
	}
	if _, err := os.Stat(configPath); err != nil {
		return fmt.Errorf("mihomo runtime config not found at %s: %w", configPath, err)
	}

	workDir := filepath.Dir(configPath)
	cmd := exec.Command(m.BinaryPath, "-d", workDir, "-f", configPath)
	configureCredential(cmd, m.ProxyUser)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start mihomo: %w", err)
	}

	done := make(chan struct{})
	m.cmd = cmd
	m.done = done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	return nil
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	cmd := m.cmd
	done := m.done
	m.cmd = nil
	m.done = nil
	m.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return nil
	}
	_ = cmd.Process.Kill()
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}

func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || m.cmd.Process == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

func (m *Manager) WaitReady(ctx context.Context) error {
	addr := fmt.Sprintf("127.0.0.1:%d", m.MixedPort)
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if !m.Running() {
			return fmt.Errorf("mihomo exited before listening on %s", addr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timeout waiting for mihomo on %s", addr)
		case <-ticker.C:
		}
	}
}
