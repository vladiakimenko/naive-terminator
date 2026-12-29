package main

import (
	"bufio"
	"context"
	"encoding/binary"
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

const (
	listenAddress    = "127.0.0.1:18080"
	dialTimeout      = 10 * time.Second
	handshakeTimeout = 10 * time.Second
)

func main() {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("MODE")))
	if mode == "" {
		mode = "upstream"
	}

	if mode != "upstream" && mode != "relay" {
		log.Fatalf("unsupported connector mode %q", mode)
	}

	target := strings.TrimSpace(os.Getenv("UPSTREAM_TARGET"))
	if err := validateTarget(target); err != nil {
		log.Fatalf("invalid UPSTREAM_TARGET: %v", err)
	}

	server := &http.Server{
		Addr:              listenAddress,
		Handler:           http.HandlerFunc(connectHandler(mode, target)),
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}

	log.Printf(
		"connector listening on %s; mode=%s; target=%s",
		listenAddress,
		mode,
		target,
	)

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("connector failed: %v", err)
	}
}

func validateTarget(target string) error {
	if target == "" {
		return fmt.Errorf("UPSTREAM_TARGET is required")
	}

	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf(
			"expected host:port (IPv6 must use [address]:port): %w",
			err,
		)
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

func connectHandler(mode, target string) http.HandlerFunc {
	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}

		var upstream net.Conn
		var err error

		switch mode {
		case "upstream":
			// Preserve existing behavior: ignore the requested destination.
			upstream, err = dialer.DialContext(
				r.Context(),
				"tcp",
				target,
			)

		case "relay":
			destination := r.Host
			if destination == "" {
				destination = r.RequestURI
			}

			upstream, err = dialSOCKS5(
				r.Context(),
				dialer,
				target,
				destination,
			)
		}

		if err != nil {
			http.Error(
				w,
				"upstream connection failed",
				http.StatusBadGateway,
			)

			log.Printf(
				"mode=%s target=%s destination=%s: %v",
				mode,
				target,
				r.Host,
				err,
			)
			return
		}
		defer upstream.Close()

		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(
				w,
				"connection hijacking unavailable",
				http.StatusInternalServerError,
			)
			return
		}

		client, buffered, err := hijacker.Hijack()
		if err != nil {
			log.Printf("could not hijack CONNECT connection: %v", err)
			return
		}
		defer client.Close()

		if _, err := buffered.WriteString(
			"HTTP/1.1 200 Connection Established\r\n\r\n",
		); err != nil {
			return
		}

		if err := buffered.Flush(); err != nil {
			return
		}

		pipe(client, buffered.Reader, upstream)
	}
}

func dialSOCKS5(
	ctx context.Context,
	dialer *net.Dialer,
	proxyAddress string,
	destination string,
) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(destination)
	if err != nil {
		return nil, fmt.Errorf(
			"invalid CONNECT destination %q: %w",
			destination,
			err,
		)
	}

	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid destination port %q", portText)
	}

	conn, err := dialer.DialContext(ctx, "tcp", proxyAddress)
	if err != nil {
		return nil, fmt.Errorf(
			"could not connect to SOCKS5 server: %w",
			err,
		)
	}

	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()

	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return nil, fmt.Errorf("could not set SOCKS5 deadline: %w", err)
	}

	// SOCKS5 greeting: version 5, one method, no authentication.
	if err := writeFull(conn, []byte{0x05, 0x01, 0x00}); err != nil {
		return nil, fmt.Errorf("SOCKS5 greeting failed: %w", err)
	}

	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return nil, fmt.Errorf(
			"could not read SOCKS5 greeting response: %w",
			err,
		)
	}

	if greeting[0] != 0x05 || greeting[1] != 0x00 {
		return nil, fmt.Errorf(
			"SOCKS5 server does not accept no-authentication (response %x %x)",
			greeting[0],
			greeting[1],
		)
	}

	request, err := makeSOCKS5ConnectRequest(host, uint16(port))
	if err != nil {
		return nil, err
	}

	if err := writeFull(conn, request); err != nil {
		return nil, fmt.Errorf("SOCKS5 CONNECT request failed: %w", err)
	}

	if err := readSOCKS5Reply(conn); err != nil {
		return nil, err
	}

	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, fmt.Errorf("could not clear SOCKS5 deadline: %w", err)
	}

	ok = true
	return conn, nil
}

func makeSOCKS5ConnectRequest(host string, port uint16) ([]byte, error) {
	request := []byte{
		0x05, // SOCKS version
		0x01, // CONNECT
		0x00, // Reserved
	}

	if ip := net.ParseIP(host); ip != nil {
		if ipv4 := ip.To4(); ipv4 != nil {
			request = append(request, 0x01)
			request = append(request, ipv4...)
		} else {
			ipv6 := ip.To16()
			if ipv6 == nil {
				return nil, fmt.Errorf("invalid IP address %q", host)
			}

			request = append(request, 0x04)
			request = append(request, ipv6...)
		}
	} else {
		domain := []byte(host)
		if len(domain) == 0 || len(domain) > 255 {
			return nil, fmt.Errorf("invalid destination domain length")
		}

		request = append(request, 0x03, byte(len(domain)))
		request = append(request, domain...)
	}

	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], port)
	request = append(request, portBytes[:]...)

	return request, nil
}

func readSOCKS5Reply(conn net.Conn) error {
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return fmt.Errorf(
			"could not read SOCKS5 CONNECT response: %w",
			err,
		)
	}

	if header[0] != 0x05 {
		return fmt.Errorf(
			"invalid SOCKS5 response version: %d",
			header[0],
		)
	}

	if header[2] != 0x00 {
		return fmt.Errorf("invalid SOCKS5 reserved field")
	}

	if header[1] != 0x00 {
		return fmt.Errorf(
			"SOCKS5 CONNECT failed with reply code 0x%02x",
			header[1],
		)
	}

	switch header[3] {
	case 0x01: // IPv4
		if _, err := io.CopyN(io.Discard, conn, 4); err != nil {
			return fmt.Errorf("invalid SOCKS5 IPv4 reply: %w", err)
		}

	case 0x03: // Domain
		var length [1]byte
		if _, err := io.ReadFull(conn, length[:]); err != nil {
			return fmt.Errorf("invalid SOCKS5 domain reply: %w", err)
		}

		if _, err := io.CopyN(
			io.Discard,
			conn,
			int64(length[0]),
		); err != nil {
			return fmt.Errorf("invalid SOCKS5 domain address: %w", err)
		}

	case 0x04: // IPv6
		if _, err := io.CopyN(io.Discard, conn, 16); err != nil {
			return fmt.Errorf("invalid SOCKS5 IPv6 reply: %w", err)
		}

	default:
		return fmt.Errorf(
			"unsupported SOCKS5 reply address type: 0x%02x",
			header[3],
		)
	}

	if _, err := io.CopyN(io.Discard, conn, 2); err != nil {
		return fmt.Errorf("invalid SOCKS5 reply port: %w", err)
	}

	return nil
}

func writeFull(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}

	return nil
}

func pipe(client net.Conn, clientReader *bufio.Reader, upstream net.Conn) {
	type result struct {
		err error
	}

	done := make(chan result, 2)

	go func() {
		_, err := io.Copy(upstream, clientReader)
		if err == nil {
			closeWrite(upstream)
		}
		done <- result{err: err}
	}()

	go func() {
		_, err := io.Copy(client, upstream)
		if err == nil {
			closeWrite(client)
		}
		done <- result{err: err}
	}()

	first := <-done

	if first.err != nil {
		_ = client.Close()
		_ = upstream.Close()
	}

	second := <-done

	if second.err != nil {
		_ = client.Close()
		_ = upstream.Close()
	}
}

func closeWrite(conn net.Conn) {
	if closer, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = closer.CloseWrite()
	}
}
