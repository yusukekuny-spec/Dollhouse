package llama

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestEngineSocketRequiresMatchingOwnerAndPair(t *testing.T) {
	const row = "1: 0100007F:1234 0100007F:4567 01 0:0 0:0 0 1000 0 9876"
	for _, tc := range []struct {
		server, client, uid int
		found, denied       bool
	}{
		{0x1234, 0x4567, 1000, true, false},
		{0x1234, 0x4567, 1001, false, true},
		{0x4567, 0x1234, 1000, false, false},
		{0x1234, 0x4568, 1000, false, false},
	} {
		found, err := checkEngineRow(strings.NewReader(row), "0100007F", tc.server, tc.client, tc.uid)
		if found != tc.found || (err != nil) != tc.denied {
			t.Errorf("%+v: got %v, %v", tc, found, err)
		}
	}
}

func TestDialEngineAcceptsLocalServer(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, _ := listener.Accept()
		accepted <- conn
	}()
	defer func() {
		listener.Close()
		if conn := <-accepted; conn != nil {
			conn.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := DialEngine(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}
