package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSyntheticHTTP(t *testing.T) {
	recorder := httptest.NewRecorder()
	handler().ServeHTTP(recorder, httptest.NewRequest("GET", "http://synthetic.invalid/", nil))
	if recorder.Code != 200 || !bytes.Contains(recorder.Body.Bytes(), []byte(marker)) {
		t.Fatal("missing synthetic HTTP marker")
	}
	for _, path := range []string{"/unknown", "/ws"} {
		recorder = httptest.NewRecorder()
		handler().ServeHTTP(recorder, httptest.NewRequest("GET", "http://synthetic.invalid"+path, nil))
		if recorder.Code < 400 {
			t.Fatal("invalid request accepted")
		}
	}
}

func TestBoundedMaskedFrame(t *testing.T) {
	mask := []byte{1, 2, 3, 4}
	data := append([]byte{0x81, 0x80 | byte(len(marker))}, mask...)
	for i, b := range []byte(marker) {
		data = append(data, b^mask[i%4])
	}
	payload, err := readFrame(bufio.NewReader(bytes.NewReader(data)))
	if err != nil || string(payload) != marker {
		t.Fatal("synthetic WebSocket payload changed")
	}
	for _, bad := range [][]byte{{0x81, 0, 0, 0, 0, 0}, {0x81, 0xff, 0, 0, 0, 0}, {0x82, 0x80, 0, 0, 0, 0}, {0x81}} {
		if _, err := readFrame(bufio.NewReader(bytes.NewReader(bad))); err == nil {
			t.Fatal("invalid frame accepted")
		}
	}
}

// net.Pipe exercises the actual upgrade handler without binding a host socket.
type syntheticHijacker struct {
	*httptest.ResponseRecorder
	connection net.Conn
}

func (w syntheticHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.connection, bufio.NewReadWriter(bufio.NewReader(w.connection), bufio.NewWriter(w.connection)), nil
}

func TestWebSocketUpgradeAndEcho(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	request := httptest.NewRequest("GET", "http://synthetic.invalid/ws", nil)
	key := base64.StdEncoding.EncodeToString([]byte("SYNTHETIC-KEY-16"))
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Key", key)
	done := make(chan struct{})
	go func() { defer close(done); websocket(syntheticHijacker{httptest.NewRecorder(), server}, request) }()
	reader := bufio.NewReader(client)
	first, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(first, "101 Switching Protocols") {
		t.Fatal("upgrade failed")
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	mask := []byte{1, 2, 3, 4}
	data := append([]byte{0x81, 0x80 | byte(len(marker))}, mask...)
	for i, b := range []byte(marker) {
		data = append(data, b^mask[i%4])
	}
	if _, err := client.Write(data); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, len(marker)+2)
	if _, err := io.ReadFull(reader, frame); err != nil || !bytes.Equal(frame, append([]byte{0x81, byte(len(marker))}, []byte(marker)...)) {
		t.Fatal("echo mismatch")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("handler did not close")
	}
}

type syntheticConnection struct{ net.Conn }

func (syntheticConnection) Close() error { return nil }

func TestServiceDNSContractsAndIndependentConnectionAttempts(t *testing.T) {
	for _, failed := range []string{"", "db:5432", "redis:6379", "mailhog:1025"} {
		var calls []string
		ready := serviceConnections(func(network, address string, budget time.Duration) (net.Conn, error) {
			if network != "tcp4" || budget != 2*time.Second {
				t.Fatal("unbounded or unexpected transport")
			}
			calls = append(calls, address)
			if address == failed {
				return nil, errors.New("synthetic unavailable")
			}
			return syntheticConnection{}, nil
		})
		if ready != (failed == "") || strings.Join(calls, ",") != "db:5432,redis:6379,mailhog:1025" {
			t.Fatal("service failure suppressed another probe")
		}
	}
}
