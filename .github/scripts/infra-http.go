// Synthetic CI transport peer, built as a single standard-library source file.
// This is not application code and is never embedded in the PixelDesk binary.
package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

const marker = "PIXELDESK_SYNTHETIC_INFRA"

func websocket(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "websocket" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "synthetic upgrade required", http.StatusBadRequest)
		return
	}
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	if err != nil || len(key) != 16 {
		http.Error(w, "synthetic key required", http.StatusBadRequest)
		return
	}
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	digest := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(digest[:]) + "\r\n\r\n")
	if rw.Flush() != nil {
		return
	}
	payload, err := readFrame(rw.Reader)
	if err != nil || string(payload) != marker {
		return
	}
	_, _ = rw.Write(append([]byte{0x81, byte(len(marker))}, []byte(marker)...))
	_ = rw.Flush()
}

func readFrame(reader *bufio.Reader) ([]byte, error) {
	header := make([]byte, 6)
	if _, err := io.ReadFull(reader, header); err != nil {
		return nil, err
	}
	size := int(header[1] & 0x7f)
	if header[0] != 0x81 || header[1]&0x80 == 0 || size > 64 {
		return nil, errors.New("invalid synthetic frame")
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, err
	}
	for i := range payload {
		payload[i] ^= header[2+i%4]
	}
	return payload, nil
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", websocket)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Synthetic CI</title><p>"+marker+"</p>")
	})
	return mux
}

func serviceConnections(dial func(string, string, time.Duration) (net.Conn, error)) bool {
	ready := true
	for _, address := range []string{"db:5432", "redis:6379", "mailhog:1025"} {
		connection, err := dial("tcp4", address, 2*time.Second)
		if err != nil {
			ready = false
			continue
		}
		_ = connection.Close()
	}
	return ready
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--services" {
		if !serviceConnections(net.DialTimeout) {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--blocked" {
		ip := net.ParseIP(os.Args[2])
		if ip == nil || ip.To4() == nil || !ip.IsPrivate() {
			os.Exit(1)
		}
		// Positive control prevents a broken local service from appearing isolated.
		local, err := net.DialTimeout("tcp4", "127.0.0.1:9000", 2*time.Second)
		if err != nil {
			os.Exit(1)
		}
		_ = local.Close()
		conn, err := net.DialTimeout("tcp4", net.JoinHostPort(ip.String(), "9000"), 2*time.Second)
		if err == nil {
			_ = conn.Close()
			os.Exit(1)
		}
		var timed net.Error
		if (errors.As(err, &timed) && timed.Timeout()) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
			return
		}
		os.Exit(1)
	}
	server := &http.Server{Addr: ":9000", Handler: handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	if server.ListenAndServe() != nil {
		os.Exit(1)
	}
}
