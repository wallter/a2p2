package addrbook

import (
	"container/list"
	"net"
	"net/netip"
)

func SourceGroup(addr string) string {
	host := addr
	if h, _, err := net.SplitHostPort(addr); err == nil {
		host = h
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return addr
	}
	ip = ip.WithZone("").Unmap()
	if ip.Is4() {
		return ip.String()
	}
	p, err := ip.Prefix(64)
	if err != nil {
		return addr
	}
	return p.String()
}

type Recent[V any] struct {
	max int
	m   map[string]*list.Element
	l   list.List
}

type recentItem[V any] struct {
	key string
	v   V
}

func NewRecent[V any](size int) *Recent[V] {
	return &Recent[V]{max: max(1, size), m: map[string]*list.Element{}}
}

func (r *Recent[V]) Use(key string) *V {
	if e := r.m[key]; e != nil {
		r.l.MoveToFront(e)
		return &e.Value.(*recentItem[V]).v
	}
	if r.l.Len() >= r.max {
		old := r.l.Back()
		r.l.Remove(old)
		delete(r.m, old.Value.(*recentItem[V]).key)
	}
	it := &recentItem[V]{key: key}
	r.m[key] = r.l.PushFront(it)
	return &it.v
}

func (r *Recent[V]) Get(key string) *V {
	if e := r.m[key]; e != nil {
		return &e.Value.(*recentItem[V]).v
	}
	return nil
}

func (r *Recent[V]) Delete(key string) {
	if e := r.m[key]; e != nil {
		r.l.Remove(e)
		delete(r.m, key)
	}
}

func (r *Recent[V]) Len() int { return r.l.Len() }
