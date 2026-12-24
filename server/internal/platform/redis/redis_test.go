package redis_test

import (
	"context"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/config"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/redis"
	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit"
)

// silent is a server that accepts connections and never answers, and counts
// them.
func silent(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := &atomic.Int32{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var open []net.Conn
		for {
			conn, err := listener.Accept()
			if err != nil {
				break
			}
			accepted.Add(1)
			open = append(open, conn)
		}
		for _, conn := range open {
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-done
	})
	return listener.Addr().String(), accepted
}

// dropping is a server that closes the connection at each GET, which go-redis
// would answer by sending it again, and counts the GETs.
func dropping(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	gets := &atomic.Int32{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				buffer := make([]byte, 4096)
				for {
					n, err := conn.Read(buffer)
					if err != nil {
						return
					}
					if strings.Contains(strings.ToLower(string(buffer[:n])), "\r\nget\r\n") {
						gets.Add(1)
						return
					}
					// The greeting is refused, as by a server without it.
					if _, err := io.WriteString(conn, "-ERR unknown command\r\n"); err != nil {
						return
					}
				}
			}()
		}
	}()
	return listener.Addr().String(), gets
}

func TestCommandIsNotRetried(t *testing.T) {
	t.Parallel()
	addr, gets := dropping(t)
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 2, Timeout: time.Second})
	defer func() { _ = client.Close() }()

	if err := client.Get(t.Context(), "name").Err(); err == nil {
		t.Fatal("a dropped command succeeded")
	}
	if n := gets.Load(); n != 1 {
		t.Errorf("the command was sent %d times, want once", n)
	}
}

// The deadline of the context ends a call before the limit of the client.
func TestContextDeadlineIsObeyed(t *testing.T) {
	t.Parallel()
	addr, _ := silent(t)
	const limit = 10 * time.Second
	client := redis.NewClient(config.Redis{Addr: addr, PoolSize: 2, Timeout: limit})
	defer func() { _ = client.Close() }()

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := client.Get(ctx, "name").Err(); err == nil {
		t.Fatal("a silent server answered")
	}
	if elapsed := time.Since(start); elapsed >= limit/2 {
		t.Errorf("returned after %s", elapsed)
	}
}

func TestClientReachesRedis(t *testing.T) {
	t.Parallel()
	server := testkit.RedisCache(t)
	client := redis.NewClient(config.Redis{Addr: server.Addr, PoolSize: 2, Timeout: time.Second})
	defer func() { _ = client.Close() }()
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Errorf("Ping: %v", err)
	}
}
