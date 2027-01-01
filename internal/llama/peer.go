package llama

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// DialEngine verifies the connected loopback socket before net/http can send
// a prompt or key. A free port and a health reply alone do not identify its
// owner. This isolates other Linux accounts, not processes sharing our UID.
func DialEngine(ctx context.Context, _ string, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("managed engines require an IPv4 loopback address")
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, err
	}
	local := conn.LocalAddr().(*net.TCPAddr)
	remote := conn.RemoteAddr().(*net.TCPAddr)
	if err := verifyEnginePeer(ctx, remote.Port, local.Port); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// LocalClient talks to engines on this computer, only over sockets that
// DialEngine has checked, and ignores proxy settings.
var LocalClient = &http.Client{Transport: &http.Transport{DialContext: DialEngine, DisableKeepAlives: true}}

// A dual-stack listener can accept IPv4 through a mapped IPv6 address.
// Linux prints each 32-bit word in native byte order in procfs.
func loopbackWord(ip net.IP) string {
	var b strings.Builder
	for len(ip) >= 4 {
		fmt.Fprintf(&b, "%08X", binary.NativeEndian.Uint32(ip))
		ip = ip[4:]
	}
	return b.String()
}

func verifyEnginePeer(ctx context.Context, server, client int) error {
	for attempt := 0; attempt < 7; attempt++ {
		for _, family := range []struct {
			path string
			ip   net.IP
		}{
			{"/proc/self/net/tcp", net.IPv4(127, 0, 0, 1).To4()},
			{"/proc/self/net/tcp6", net.IPv4(127, 0, 0, 1).To16()},
		} {
			f, err := os.Open(family.path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("checking the local engine owner: %w", err)
			}
			found, err := checkEngineRow(f, loopbackWord(family.ip), server, client, os.Geteuid())
			f.Close()
			if err != nil || found {
				return err
			}
		}
		// A connection can complete before the server has called accept.
		if attempt < 6 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After((10 << attempt) * time.Millisecond):
			}
		}
	}
	return errors.New("could not verify the local engine socket owner in Linux procfs")
}

func checkEngineRow(r io.Reader, ip string, server, client, uid int) (bool, error) {
	src, dst := fmt.Sprintf("%s:%04X", ip, server), fmt.Sprintf("%s:%04X", ip, client)
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		line := scan.Text()
		if !strings.Contains(line, src) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 || fields[1] != src || fields[2] != dst || fields[3] != "01" || fields[9] == "0" {
			continue
		}
		if fields[7] != strconv.Itoa(uid) {
			return false, errors.New("the local engine socket belongs to another account")
		}
		return true, nil
	}
	return false, scan.Err()
}
