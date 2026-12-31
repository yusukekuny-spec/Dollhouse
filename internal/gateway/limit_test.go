package gateway

import (
	"io"
	"net"
	"testing"
	"time"
)

// A listener holds at most so many connections from one address and in all;
// past that a new one is closed at once, and a slot comes back on close.
func TestConnectionsAreLimited(t *testing.T) {
	raw, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := LimitConnections(raw, 3, 2)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { // greet, then hold the connection until the other end closes it
				c.Write([]byte("hi"))
				io.Copy(io.Discard, c)
				c.Close()
			}()
		}
	}()
	dial := func(from string) (net.Conn, bool) {
		t.Helper()
		d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}, Timeout: 3 * time.Second}
		c, err := d.Dial("tcp4", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		b := make([]byte, 2)
		_, err = io.ReadFull(c, b)
		return c, err == nil && string(b) == "hi"
	}
	a, ok1 := dial("127.0.0.1")
	b, ok2 := dial("127.0.0.1")
	if !ok1 || !ok2 {
		t.Fatal("the first two connections were refused")
	}
	if c, ok := dial("127.0.0.1"); ok {
		t.Error("a third connection from one address was held")
	} else {
		c.Close()
	}
	other, ok := dial("127.0.0.2")
	if !ok {
		t.Fatal("another address was refused")
	}
	if c, ok := dial("127.0.0.3"); ok {
		t.Error("a fourth connection in all was held")
	} else {
		c.Close()
	}
	a.Close()
	time.Sleep(100 * time.Millisecond) // the server side sees the close
	if c, ok := dial("127.0.0.1"); !ok {
		t.Error("the slot did not come back")
	} else {
		c.Close()
	}
	b.Close()
	other.Close()
}
