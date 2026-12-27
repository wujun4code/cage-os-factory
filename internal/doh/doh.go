package doh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Server is a lightweight local DNS-over-HTTPS (RFC 8484) forwarder listening on UDP & TCP.
// Every DNS wire query is sent strictly via the configured local HTTP/SOCKS proxy to DoH endpoints,
// preventing direct UDP 53 DNS leaks.
type Server struct {
	ListenAddr string
	Endpoints  []string
	ProxyURL   string
	HTTPClient *http.Client

	mu       sync.Mutex
	udpConn  *net.UDPConn
	tcpLn    net.Listener
	cancel   context.CancelFunc
	running  bool
}

func NewServer(listenAddr string, endpoints []string, proxyURL string) (*Server, error) {
	if listenAddr == "" {
		listenAddr = "127.0.0.1:53"
	}
	if len(endpoints) == 0 {
		endpoints = []string{
			"https://1.1.1.1/dns-query",
			"https://8.8.8.8/dns-query",
		}
	}
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: 8 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 8 * time.Second,
		IdleConnTimeout:     30 * time.Second,
	}
	if proxyURL != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url %q: %w", proxyURL, err)
		}
		tr.Proxy = http.ProxyURL(parsed)
	}
	return &Server{
		ListenAddr: listenAddr,
		Endpoints:  endpoints,
		ProxyURL:   proxyURL,
		HTTPClient: &http.Client{
			Transport: tr,
			Timeout:   10 * time.Second,
		},
	}, nil
}

func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}

	udpAddr, err := net.ResolveUDPAddr("udp", s.ListenAddr)
	if err != nil {
		return fmt.Errorf("resolve udp %s: %w", s.ListenAddr, err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return fmt.Errorf("listen udp %s: %w", s.ListenAddr, err)
	}

	tcpLn, err := net.Listen("tcp", s.ListenAddr)
	if err != nil {
		_ = udpConn.Close()
		return fmt.Errorf("listen tcp %s: %w", s.ListenAddr, err)
	}

	// The server outlives the caller: a control-socket request ("cage-net mode local") starts it with a
	// context that is cancelled as soon as the request returns. Only Stop ends the server.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.udpConn = udpConn
	s.tcpLn = tcpLn
	s.cancel = cancel
	s.running = true

	go s.serveUDP(runCtx, udpConn)
	go s.serveTCP(runCtx, tcpLn)
	return nil
}

func (s *Server) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return nil
	}
	s.running = false
	if s.cancel != nil {
		s.cancel()
	}
	var errs []error
	if s.udpConn != nil {
		if err := s.udpConn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
		s.udpConn = nil
	}
	if s.tcpLn != nil {
		if err := s.tcpLn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
		s.tcpLn = nil
	}
	return errors.Join(errs...)
}

func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.udpConn != nil {
		return s.udpConn.LocalAddr().String()
	}
	return s.ListenAddr
}

func (s *Server) serveUDP(ctx context.Context, conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		query := make([]byte, n)
		copy(query, buf[:n])
		go func() {
			resp, err := s.Forward(ctx, query)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(resp, remote)
		}()
	}
}

func (s *Server) serveTCP(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go s.handleTCPConn(ctx, conn)
	}
}

func (s *Server) handleTCPConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	var length uint16
	if err := binary.Read(conn, binary.BigEndian, &length); err != nil {
		return
	}
	if length == 0 || length > 8192 {
		return
	}
	query := make([]byte, length)
	if _, err := io.ReadFull(conn, query); err != nil {
		return
	}
	resp, err := s.Forward(ctx, query)
	if err != nil {
		return
	}
	var outLen [2]byte
	binary.BigEndian.PutUint16(outLen[:], uint16(len(resp)))
	_, _ = conn.Write(outLen[:])
	_, _ = conn.Write(resp)
}

// Forward sends a raw DNS wire query over HTTPS (RFC 8484) across configured endpoints with failover.
func (s *Server) Forward(ctx context.Context, dnsQuery []byte) ([]byte, error) {
	if len(dnsQuery) < 12 {
		return nil, errors.New("dns query too short")
	}
	var lastErr error
	for _, ep := range s.Endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, bytes.NewReader(dnsQuery))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		resp, err := s.HTTPClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("doh %s: %w", ep, err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 65536))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("doh %s status %d", ep, resp.StatusCode)
			continue
		}
		if len(body) < 12 {
			lastErr = fmt.Errorf("doh %s short response (%d bytes)", ep, len(body))
			continue
		}
		return body, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no doh endpoints configured")
	}
	return nil, lastErr
}
