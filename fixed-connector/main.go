package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const listenAddress = "127.0.0.1:18080"

func main() {
	target := strings.TrimSpace(os.Getenv("UPSTREAM_TARGET"))
	if err := validateTarget(target); err != nil {
		log.Fatalf("invalid UPSTREAM_TARGET: %v", err)
	}

	server := &http.Server{
		Addr:              listenAddress,
		Handler:           http.HandlerFunc(connectHandler(target)),
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}

	log.Printf("fixed TCP connector listening on %s; destination=%s", listenAddress, target)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("fixed TCP connector failed: %v", err)
	}
}

func validateTarget(target string) error {
	if target == "" {
		return fmt.Errorf("UPSTREAM_TARGET is required in upstream mode")
	}

	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf("expected host:port (IPv6 must use [address]:port): %w", err)
	}
	if host == "" {
		return fmt.Errorf("destination host is empty")
	}

	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("destination port must be between 1 and 65535")
	}

	return nil
}

func connectHandler(target string) http.HandlerFunc {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}

		// Deliberately ignore r.Host / r.URL.Host.
		// Every authenticated Naive connection is sent to the one fixed target.
		upstream, err := dialer.DialContext(r.Context(), "tcp", target)
		if err != nil {
			http.Error(w, "upstream connection failed", http.StatusBadGateway)
			log.Printf("could not connect to fixed destination %s: %v", target, err)
			return
		}
		defer upstream.Close()

		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "connection hijacking unavailable", http.StatusInternalServerError)
			return
		}

		client, buffered, err := hijacker.Hijack()
		if err != nil {
			log.Printf("could not hijack CONNECT connection: %v", err)
			return
		}
		defer client.Close()

		if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		if err := buffered.Flush(); err != nil {
			return
		}

		pipe(client, buffered.Reader, upstream)
	}
}

func pipe(client net.Conn, clientReader *bufio.Reader, upstream net.Conn) {
	done := make(chan struct{}, 2)

	go func() {
		_, _ = io.Copy(upstream, clientReader)
		closeWrite(upstream)
		done <- struct{}{}
	}()

	go func() {
		_, _ = io.Copy(client, upstream)
		closeWrite(client)
		done <- struct{}{}
	}()

	<-done
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func closeWrite(conn net.Conn) {
	if closer, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = closer.CloseWrite()
	}
}
