package doh

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestServer_ForwardAndFailoverUDPAndTCP(t *testing.T) {
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer badSrv.Close()

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/dns-message" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		q, _ := io.ReadAll(r.Body)
		resp := make([]byte, len(q))
		copy(resp, q)
		resp[2] |= 0x80 // mark QR=1 response
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(resp)
	}))
	defer goodSrv.Close()

	srv, err := NewServer("127.0.0.1:0", []string{badSrv.URL, goodSrv.URL}, "")
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	// Bind ephemeral UDP/TCP ports separately using an unused port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	srv.ListenAddr = addr

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() { _ = srv.Stop() }()

	query := []byte{
		0xab, 0xcd, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0x03, 'c', 'o', 'm', 0x00,
		0x00, 0x01, 0x00, 0x01,
	}

	// Test UDP query
	uconn, err := net.DialTimeout("udp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer uconn.Close()
	_ = uconn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := uconn.Write(query); err != nil {
		t.Fatalf("udp write: %v", err)
	}
	buf := make([]byte, 512)
	n, err := uconn.Read(buf)
	if err != nil {
		t.Fatalf("udp read: %v", err)
	}
	if n != len(query) || buf[0] != 0xab || buf[1] != 0xcd || buf[2]&0x80 == 0 {
		t.Fatalf("unexpected udp dns reply: %x", buf[:n])
	}

	// Test TCP query
	tconn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial tcp: %v", err)
	}
	defer tconn.Close()
	_ = tconn.SetDeadline(time.Now().Add(3 * time.Second))
	var qlen [2]byte
	binary.BigEndian.PutUint16(qlen[:], uint16(len(query)))
	_, _ = tconn.Write(qlen[:])
	_, _ = tconn.Write(query)

	var rlen uint16
	if err := binary.Read(tconn, binary.BigEndian, &rlen); err != nil {
		t.Fatalf("tcp read len: %v", err)
	}
	rbuf := make([]byte, rlen)
	if _, err := io.ReadFull(tconn, rbuf); err != nil {
		t.Fatalf("tcp read body: %v", err)
	}
	if rbuf[0] != 0xab || rbuf[2]&0x80 == 0 {
		t.Fatalf("unexpected tcp dns reply: %x", rbuf)
	}
}

func TestServer_KeepsForwardingAfterStartContextIsCancelled(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = w.Write(body)
	}))
	defer upstream.Close()
	srv, err := NewServer("127.0.0.1:0", []string{upstream.URL}, "")
	if err != nil {
		t.Fatal(err)
	}
	// "cage-net mode local" starts the server from an HTTP request whose context ends with the reply.
	ctx, cancel := context.WithCancel(context.Background())
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	cancel()

	conn, err := net.Dial("udp", srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write(make([]byte, 20))
	if n, err := conn.Read(make([]byte, 64)); err != nil || n != 20 {
		t.Fatalf("no answer after the start context was cancelled: n=%d err=%v", n, err)
	}
}
