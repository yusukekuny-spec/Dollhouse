package gateway

import (
	"net"
	"sync"
)

// LimitConnections caps how many connections l holds at once, in all and from
// one address, so that callers without a key cannot use up Saya's open files.
// A connection past either cap is closed as soon as it is accepted.
func LimitConnections(l net.Listener, total, perAddress int) net.Listener {
	return &limited{Listener: l, total: total, perAddress: perAddress, from: map[string]int{}}
}

type limited struct {
	net.Listener
	total, perAddress int
	mu                sync.Mutex
	open              int
	from              map[string]int
}

func (l *limited) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		who, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		l.mu.Lock()
		ok := l.open < l.total && l.from[who] < l.perAddress
		if ok {
			l.open++
			l.from[who]++
		}
		l.mu.Unlock()
		if !ok {
			c.Close()
			continue
		}
		return &counted{Conn: c, done: sync.OnceFunc(func() {
			l.mu.Lock()
			l.open--
			if l.from[who]--; l.from[who] <= 0 {
				delete(l.from, who)
			}
			l.mu.Unlock()
		})}, nil
	}
}

// counted gives its place back once, when it is closed.
type counted struct {
	net.Conn
	done func()
}

func (c *counted) Close() error {
	c.done()
	return c.Conn.Close()
}
