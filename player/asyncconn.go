package player

import (
	"log"
	"net"
	"sync"
)

const maxBacklogBytes = 8 << 20

const maxCoalescedWrite = 64 * 1024

type asyncConn struct {
	net.Conn
	mu        sync.Mutex
	queue     [][]byte
	pending   int
	bytes     int
	wake      chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func NewAsyncConn(conn net.Conn) net.Conn {
	ac := &asyncConn{
		Conn:   conn,
		wake:   make(chan struct{}, 1),
		closed: make(chan struct{}),
	}
	go ac.writeLoop()
	return ac
}

func (ac *asyncConn) writeLoop() {
	for {
		select {
		case <-ac.wake:
		case <-ac.closed:
			return
		}
		ac.mu.Lock()
		batch := ac.queue
		ac.queue = nil
		ac.mu.Unlock()
		for len(batch) > 0 {
			data, n := coalesce(batch)
			batch = batch[n:]
			_, err := ac.Conn.Write(data)
			ac.mu.Lock()
			ac.pending -= n
			ac.bytes -= len(data)
			ac.mu.Unlock()
			if err != nil {
				select {
				case <-ac.closed:
				default:
					log.Println("Write to", ac.Conn.RemoteAddr(), "failed, closing:", err)
				}
				ac.Close()
				return
			}
		}
	}
}

func coalesce(batch [][]byte) ([]byte, int) {
	if len(batch) == 1 || len(batch[0]) >= maxCoalescedWrite {
		return batch[0], 1
	}
	buf := make([]byte, 0, maxCoalescedWrite)
	i := 0
	for i < len(batch) && len(buf)+len(batch[i]) <= maxCoalescedWrite {
		buf = append(buf, batch[i]...)
		i++
	}
	return buf, i
}

func Backlog(conn net.Conn) int {
	if ac, ok := conn.(*asyncConn); ok {
		ac.mu.Lock()
		defer ac.mu.Unlock()
		return ac.pending
	}
	return 0
}

func (ac *asyncConn) Write(b []byte) (int, error) {
	data := make([]byte, len(b))
	copy(data, b)
	return ac.WriteOwned(data)
}

func (ac *asyncConn) WriteOwned(b []byte) (int, error) {
	select {
	case <-ac.closed:
		return 0, net.ErrClosed
	default:
	}
	ac.mu.Lock()
	if ac.bytes+len(b) > maxBacklogBytes {
		ac.mu.Unlock()
		log.Println("Client send backlog over 8 MiB, dropping connection:", ac.Conn.RemoteAddr())
		ac.Close()
		return 0, net.ErrClosed
	}
	ac.queue = append(ac.queue, b)
	ac.pending++
	ac.bytes += len(b)
	ac.mu.Unlock()
	select {
	case ac.wake <- struct{}{}:
	default:
	}
	return len(b), nil
}

func WriteOwned(conn net.Conn, b []byte) (int, error) {
	if ac, ok := conn.(*asyncConn); ok {
		return ac.WriteOwned(b)
	}
	return conn.Write(b)
}

func (ac *asyncConn) Close() error {
	ac.closeOnce.Do(func() {
		close(ac.closed)
	})
	return ac.Conn.Close()
}
