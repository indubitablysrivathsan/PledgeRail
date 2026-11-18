package repository

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cache is transient only. Nothing correctness-critical may depend on it.
type Cache interface {
	Get(ctx context.Context, key string) (string, bool)
	Set(ctx context.Context, key, val string, ttl time.Duration)
	Del(ctx context.Context, key string)
}

type MemCache struct {
	mu sync.Mutex
	m  map[string]struct {
		v   string
		exp time.Time
	}
}

func NewMemCache() *MemCache {
	return &MemCache{m: map[string]struct {
		v   string
		exp time.Time
	}{}}
}

func (c *MemCache) Get(_ context.Context, k string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok || time.Now().After(e.exp) {
		return "", false
	}
	return e.v, true
}

func (c *MemCache) Set(_ context.Context, k, v string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[k] = struct {
		v   string
		exp time.Time
	}{v, time.Now().Add(ttl)}
}

func (c *MemCache) Del(_ context.Context, k string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, k)
}

// KeyDBCache speaks minimal RESP (GET/SET EX/DEL) to KeyDB. Errors degrade to cache
// misses so the application keeps working when KeyDB is unavailable.
type KeyDBCache struct{ addr string }

func NewKeyDBCache(rawURL string) (*KeyDBCache, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	return &KeyDBCache{addr: u.Host}, nil
}

func (c *KeyDBCache) do(args ...string) (string, bool) {
	conn, err := net.DialTimeout("tcp", c.addr, 500*time.Millisecond)
	if err != nil {
		return "", false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	var sb strings.Builder
	fmt.Fprintf(&sb, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&sb, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := conn.Write([]byte(sb.String())); err != nil {
		return "", false
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	switch line[0] {
	case '+', ':':
		return line[1:], true
	case '$':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return "", false
		}
		buf := make([]byte, n+2)
		if _, err := ioReadFull(r, buf); err != nil {
			return "", false
		}
		return string(buf[:n]), true
	}
	return "", false
}

func ioReadFull(r *bufio.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (c *KeyDBCache) Get(_ context.Context, k string) (string, bool) { return c.do("GET", k) }
func (c *KeyDBCache) Set(_ context.Context, k, v string, ttl time.Duration) {
	c.do("SET", k, v, "EX", strconv.Itoa(int(ttl.Seconds())))
}
func (c *KeyDBCache) Del(_ context.Context, k string) { c.do("DEL", k) }
