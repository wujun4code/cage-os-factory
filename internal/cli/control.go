package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/config"
	"github.com/wujun4code/cage-os-factory/internal/gate"
)

type ControlServer struct {
	SocketPath string
	ConfigPath string
	Engine     *gate.Engine
	srv        *http.Server
	ln         net.Listener
}

func NewControlServer(socketPath, configPath string, engine *gate.Engine) *ControlServer {
	return &ControlServer{
		SocketPath: socketPath,
		ConfigPath: configPath,
		Engine:     engine,
	}
}

func (cs *ControlServer) Start() error {
	if cs.SocketPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(cs.SocketPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(cs.SocketPath)
	ln, err := net.Listen("unix", cs.SocketPath)
	if err != nil {
		return fmt.Errorf("listen control socket %s: %w", cs.SocketPath, err)
	}
	_ = os.Chmod(cs.SocketPath, 0660)

	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, cs.Engine.Status())
	})
	mux.HandleFunc("/check", func(w http.ResponseWriter, r *http.Request) {
		rep := cs.Engine.RunCheck(r.Context())
		writeJSON(w, http.StatusOK, rep)
	})
	mux.HandleFunc("/sync-identity", func(w http.ResponseWriter, r *http.Request) {
		prof, geo, err := cs.Engine.SyncIdentity(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profile": prof, "geo": geo})
	})
	mux.HandleFunc("/mode", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode config.NetworkMode `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		st, err := cs.Engine.SetMode(r.Context(), body.Mode)
		cfg := cs.Engine.Config()
		_ = config.Save(cs.ConfigPath, cfg)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "status": st})
			return
		}
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("/gate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		switch body.Action {
		case "open":
			st, err := cs.Engine.Reconcile(r.Context())
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "status": st})
				return
			}
			writeJSON(w, http.StatusOK, st)
		case "close":
			if err := cs.Engine.CloseGate(r.Context(), "manual gate close"); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, cs.Engine.Status())
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "action must be open or close"})
		}
	})

	cs.ln = ln
	cs.srv = &http.Server{Handler: mux}
	go func() {
		_ = cs.srv.Serve(ln)
	}()
	return nil
}

func (cs *ControlServer) Stop() {
	if cs.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = cs.srv.Shutdown(ctx)
	}
	if cs.SocketPath != "" {
		_ = os.Remove(cs.SocketPath)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func callDaemon(socketPath, method, endpoint string, payload any) ([]byte, int, error) {
	client := &http.Client{
		Timeout: 25 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socketPath)
			},
		},
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://cage-netd"+endpoint, body)
	if err != nil {
		return nil, 0, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}
