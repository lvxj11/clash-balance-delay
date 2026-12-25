package outboundgroup

import (
	"testing"
	"time"

	"github.com/metacubex/mihomo/common/structure"
	C "github.com/metacubex/mihomo/constant"

	"github.com/stretchr/testify/require"
)

// delayTestProxy only implements the two C.Proxy methods the strategies and
// the filter read; the embedded nil interface covers the rest.
type delayTestProxy struct {
	C.Proxy
	alive bool
	delay uint16
}

func newDelayTestProxy(alive bool, delay uint16) *delayTestProxy {
	return &delayTestProxy{alive: alive, delay: delay}
}

func (p *delayTestProxy) AliveForTestUrl(url string) bool {
	return p.alive
}

func (p *delayTestProxy) LastDelayForTestUrl(url string) uint16 {
	if !p.alive || p.delay == 0 || p.delay == noDelayRecord {
		return noDelayRecord
	}
	return p.delay
}

func pickFirstAlive(proxies []C.Proxy, _ *C.Metadata, _ bool) C.Proxy {
	for _, proxy := range proxies {
		if proxy.AliveForTestUrl(testUrl) {
			return proxy
		}
	}
	return proxies[0]
}

func pickLastAlive(proxies []C.Proxy, _ *C.Metadata, _ bool) C.Proxy {
	for i := len(proxies) - 1; i >= 0; i-- {
		if proxies[i].AliveForTestUrl(testUrl) {
			return proxies[i]
		}
	}
	return proxies[0]
}

func TestDelayFilterDisabled(t *testing.T) {
	slow := newDelayTestProxy(true, 500)
	fast := newDelayTestProxy(true, 50)
	proxies := []C.Proxy{slow, fast}

	fn := withDelayFilter(strategyRoundRobin(testUrl), delayFilterOption{url: testUrl})
	require.Equal(t, slow, fn(proxies, request("", "a.example.com"), false))
}

func TestDelayFilterMaxDelay(t *testing.T) {
	slow := newDelayTestProxy(true, 500)
	fast := newDelayTestProxy(true, 100)
	fallback := newDelayTestProxy(true, 1)
	proxies := []C.Proxy{slow, fast}

	fn := withDelayFilter(pickFirstAlive, delayFilterOption{
		url: testUrl, maxDelay: 300, strict: true, emptyFallback: fallback,
	})
	require.Equal(t, fast, fn(proxies, nil, false))
}

func TestDelayFilterNoQualifiedFallback(t *testing.T) {
	slow := newDelayTestProxy(true, 500)
	slower := newDelayTestProxy(true, 600)
	fallback := newDelayTestProxy(true, 1)
	proxies := []C.Proxy{slow, slower}

	relaxed := withDelayFilter(pickFirstAlive, delayFilterOption{url: testUrl, maxDelay: 300})
	require.Equal(t, slow, relaxed(proxies, nil, false), "strict=false falls back to upstream selection")

	strict := withDelayFilter(pickFirstAlive, delayFilterOption{
		url: testUrl, maxDelay: 300, strict: true, emptyFallback: fallback,
	})
	require.Equal(t, fallback, strict(proxies, nil, false), "strict=true uses empty-fallback")
}

func TestDelayFilterLowestDelayCount(t *testing.T) {
	unrecorded := newDelayTestProxy(true, noDelayRecord)
	p1 := newDelayTestProxy(true, 50)
	p2 := newDelayTestProxy(true, 10)
	p3 := newDelayTestProxy(true, 100)
	proxies := []C.Proxy{unrecorded, p1, p2, p3}

	fn := withDelayFilter(strategyRoundRobin(testUrl), delayFilterOption{
		url: testUrl, lowestCount: 2,
	})
	seen := map[C.Proxy]int{}
	for i := 0; i < 6; i++ {
		got := fn(proxies, request("", "a.example.com"), true)
		seen[got]++
	}
	require.Equal(t, map[C.Proxy]int{p1: 3, p2: 3}, seen,
		"only the two lowest recorded nodes are used; unrecorded and slower nodes are excluded")
}

func TestDelayFilterLowestDelayCountFewerRecordsThanK(t *testing.T) {
	unrecorded := newDelayTestProxy(true, noDelayRecord)
	p1 := newDelayTestProxy(true, 50)
	p2 := newDelayTestProxy(true, 10)
	proxies := []C.Proxy{unrecorded, p1, p2}

	fn := withDelayFilter(pickFirstAlive, delayFilterOption{url: testUrl, lowestCount: 10})
	require.Equal(t, p1, fn(proxies, nil, false), "unrecorded nodes are never filled in to reach K")
}

func TestDelayFilterLowestDelayCountNoRecords(t *testing.T) {
	p0 := newDelayTestProxy(true, noDelayRecord)
	p1 := newDelayTestProxy(true, noDelayRecord)
	fallback := newDelayTestProxy(true, 1)
	proxies := []C.Proxy{p0, p1}

	relaxed := withDelayFilter(pickFirstAlive, delayFilterOption{url: testUrl, lowestCount: 2})
	require.Equal(t, p0, relaxed(proxies, nil, false))

	strict := withDelayFilter(pickFirstAlive, delayFilterOption{
		url: testUrl, lowestCount: 2, strict: true, emptyFallback: fallback,
	})
	require.Equal(t, fallback, strict(proxies, nil, false))
}

func TestDelayFilterCombined(t *testing.T) {
	p0 := newDelayTestProxy(true, 80)
	p1 := newDelayTestProxy(true, 50)
	p2 := newDelayTestProxy(true, 120)
	p3 := newDelayTestProxy(true, 20)
	proxies := []C.Proxy{p0, p1, p2, p3}

	opt := delayFilterOption{url: testUrl, maxDelay: 90, lowestCount: 2}
	require.Equal(t, p1, withDelayFilter(pickFirstAlive, opt)(proxies, nil, false))
	require.Equal(t, p3, withDelayFilter(pickLastAlive, opt)(proxies, nil, false))
}

func TestDelayFilterLiveMaxDelayAndStrict(t *testing.T) {
	p0 := newDelayTestProxy(true, 100)
	fallback := newDelayTestProxy(true, 1)
	proxies := []C.Proxy{p0}

	fn := withDelayFilter(pickFirstAlive, delayFilterOption{
		url: testUrl, maxDelay: 300, strict: true, emptyFallback: fallback,
	})
	require.Equal(t, p0, fn(proxies, nil, false))

	p0.delay = 500 // no TTL applies to max-delay; the next dispatch sees it immediately
	require.Equal(t, fallback, fn(proxies, nil, false))
}

func TestDelayFilterLowestDelayTTLRefresh(t *testing.T) {
	p0 := newDelayTestProxy(true, 100)
	p1 := newDelayTestProxy(true, 50)
	proxies := []C.Proxy{p0, p1}

	fn := withDelayFilter(pickFirstAlive, delayFilterOption{
		url: testUrl, lowestCount: 1, ttl: 5 * time.Millisecond,
	})
	require.Equal(t, p1, fn(proxies, nil, false))

	p0.delay = 10
	p1.delay = 80
	time.Sleep(30 * time.Millisecond) // let the cached ranking expire
	require.Equal(t, p0, fn(proxies, nil, false))
}

func TestDelayFilterPrefersQualifiedOverStrategyFallback(t *testing.T) {
	slow := newDelayTestProxy(true, 500)
	fast := newDelayTestProxy(true, 100)
	fallback := newDelayTestProxy(true, 1)
	proxies := []C.Proxy{slow, fast}

	// Simulates a strategy giving up and returning proxies[0] although a
	// qualified node exists elsewhere in the list.
	alwaysFirst := func(proxies []C.Proxy, _ *C.Metadata, _ bool) C.Proxy { return proxies[0] }
	fn := withDelayFilter(alwaysFirst, delayFilterOption{
		url: testUrl, maxDelay: 300, strict: true, emptyFallback: fallback,
	})
	require.Equal(t, fast, fn(proxies, nil, false))
}

func TestLoadBalanceOptionDelayDecode(t *testing.T) {
	decoder := structure.NewDecoder(structure.Option{TagName: "group", WeaklyTypedInput: true})
	var opt LoadBalanceOption
	err := decoder.Decode(map[string]any{
		"strategy":           "round-robin",
		"max-delay":          300,
		"lowest-delay-count": 10,
		"lowest-delay-ttl":   5,
		"strict":             true,
	}, &opt)
	require.NoError(t, err)
	require.Equal(t, "round-robin", opt.Strategy)
	require.Equal(t, uint16(300), opt.MaxDelay)
	require.Equal(t, uint16(10), opt.LowestDelayCount)
	require.Equal(t, uint(5), opt.LowestDelayTTL)
	require.True(t, opt.Strict)
}
