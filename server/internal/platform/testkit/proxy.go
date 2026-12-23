package testkit

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
)

// proxy forwards one local address to a dedicated container. Docker gives a
// container a new port each time it starts, and the address of the proxy stays.
// It also imitates a pause by holding what both sides send.
type proxy struct {
	address string

	mu       sync.Mutex
	target   string
	listener net.Listener // nil while the server is stopped
	links    map[*link]struct{}
	// flowing is closed while bytes may pass, and replaced by a pause.
	flowing chan struct{}
}

// link is one connection of a client and the one opened for it to the server.
type link struct {
	client, server net.Conn
	once           sync.Once
	done           chan struct{}
}

func (l *link) close() {
	l.once.Do(func() {
		close(l.done)
		_ = l.client.Close()
		_ = l.server.Close()
	})
}

// newProxy listens on a port below the range that the system gives away by
// itself, so that nothing takes it while the server is stopped.
func newProxy(target string) (*proxy, error) {
	p := &proxy{target: target, links: map[*link]struct{}{}, flowing: make(chan struct{})}
	close(p.flowing)

	var err error
	for range 100 {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(20000+rand.IntN(10000)))
		var listener net.Listener
		if listener, err = listen(address); err != nil {
			continue
		}
		p.address, p.listener = address, listener
		go p.accept(listener)
		return p, nil
	}
	return nil, err
}

// listen needs no cancellation: binding a local port does not block.
func listen(address string) (net.Listener, error) {
	var config net.ListenConfig
	return config.Listen(context.Background(), "tcp", address)
}

// up listens again, after down, and forwards to the new target.
func (p *proxy) up(target string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.target = target
	if p.listener != nil {
		return nil
	}
	listener, err := listen(p.address)
	if err != nil {
		return err
	}
	p.listener = listener
	go p.accept(listener)
	return nil
}

// down refuses new connections and ends the open ones.
func (p *proxy) down() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != nil {
		_ = p.listener.Close()
		p.listener = nil
	}
	for l := range p.links {
		l.close()
	}
	clear(p.links)
	p.resumeLocked()
}

func (p *proxy) pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.flowing:
		p.flowing = make(chan struct{})
	default: // already paused
	}
}

func (p *proxy) resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resumeLocked()
}

func (p *proxy) resumeLocked() {
	select {
	case <-p.flowing:
	default:
		close(p.flowing)
	}
}

func (p *proxy) gate() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.flowing
}

func (p *proxy) accept(listener net.Listener) {
	for {
		client, err := listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		go p.serve(listener, client)
	}
}

func (p *proxy) serve(listener net.Listener, client net.Conn) {
	p.mu.Lock()
	target := p.target
	p.mu.Unlock()

	dialer := net.Dialer{Timeout: stepTimeout}
	server, err := dialer.DialContext(context.Background(), "tcp", target)
	if err != nil {
		_ = client.Close()
		return
	}
	l := &link{client: client, server: server, done: make(chan struct{})}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener != listener { // stopped while dialing
		l.close()
		return
	}
	p.links[l] = struct{}{}
	go p.pipe(l, server, client)
	go p.pipe(l, client, server)
}

func (p *proxy) pipe(l *link, to, from net.Conn) {
	defer func() {
		l.close()
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.links, l)
	}()

	buffer := make([]byte, 32*1024)
	for {
		n, readErr := from.Read(buffer)
		if n > 0 {
			select {
			case <-p.gate():
			case <-l.done:
				return
			}
			if _, err := to.Write(buffer[:n]); err != nil {
				return
			}
		}
		if readErr != nil {
			return
		}
	}
}
