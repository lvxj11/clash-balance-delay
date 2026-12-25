package outboundgroup

import (
	"sync/atomic"
	"time"

	C "github.com/metacubex/mihomo/constant"

	"golang.org/x/exp/slices"
)

const (
	defaultLowestDelayTTL = 5 * time.Second
	noDelayRecord         = uint16(0xffff)
)

// delayFilterOption carries the group's delay filtering options. The zero
// value disables everything, so an unconfigured group behaves exactly like the
// upstream strategy.
type delayFilterOption struct {
	url           string
	maxDelay      uint16 // ms; 0 = unlimited
	lowestCount   uint16 // top-K lowest delay nodes; 0 = disabled
	ttl           time.Duration
	strict        bool
	emptyFallback C.Proxy
}

func (o delayFilterOption) enabled() bool {
	return o.maxDelay > 0 || o.lowestCount > 0
}

// delayFilterProxy overrides only AliveForTestUrl so that strategies see a
// node outside the configured filter as if it were down. The wrapped slice
// keeps the exact same length and order as the original, so round-robin
// indexes, consistent-hashing buckets and sticky-sessions cache indexes stay
// valid.
type delayFilterProxy struct {
	C.Proxy
	url      string
	maxDelay uint16
	allowed  []bool // top-K membership by index; nil when lowest-delay-count is off
	index    int
}

func (p delayFilterProxy) AliveForTestUrl(url string) bool {
	if url != p.url {
		return p.Proxy.AliveForTestUrl(url)
	}
	if !p.Proxy.AliveForTestUrl(url) {
		return false
	}
	if p.allowed != nil && !p.allowed[p.index] {
		return false
	}
	if p.maxDelay > 0 && p.Proxy.LastDelayForTestUrl(url) > p.maxDelay {
		return false
	}
	return true
}

// delayFilterSnapshot is an immutable view of one proxies slice: the wrapped
// proxies handed to the strategy plus the top-K membership snapshot (when
// enabled). It is swapped atomically, so concurrent dispatches stay lock-free.
type delayFilterSnapshot struct {
	src      []C.Proxy // identity anchor of the source slice
	wrapped  []C.Proxy
	deadline time.Time // ranking expiry; zero when no TTL applies
}

type delayRank struct {
	index int
	delay uint16
}

func newDelayFilterSnapshot(opt delayFilterOption, proxies []C.Proxy) *delayFilterSnapshot {
	var allowed []bool
	if opt.lowestCount > 0 {
		// Only nodes that are alive and have a delay record are ranked.
		ranked := make([]delayRank, 0, len(proxies))
		for i, proxy := range proxies {
			delay := proxy.LastDelayForTestUrl(opt.url)
			if delay == noDelayRecord {
				continue
			}
			if opt.maxDelay > 0 && delay > opt.maxDelay {
				continue
			}
			ranked = append(ranked, delayRank{index: i, delay: delay})
		}
		slices.SortFunc(ranked, func(a, b delayRank) int {
			if a.delay != b.delay {
				return int(a.delay) - int(b.delay)
			}
			return a.index - b.index
		})
		if len(ranked) > int(opt.lowestCount) {
			ranked = ranked[:opt.lowestCount]
		}
		allowed = make([]bool, len(proxies))
		for _, r := range ranked {
			allowed[r.index] = true
		}
	}

	wrapped := make([]C.Proxy, len(proxies))
	for i, proxy := range proxies {
		wrapped[i] = delayFilterProxy{
			Proxy:    proxy,
			url:      opt.url,
			maxDelay: opt.maxDelay,
			allowed:  allowed,
			index:    i,
		}
	}

	snap := &delayFilterSnapshot{src: proxies, wrapped: wrapped}
	if opt.lowestCount > 0 {
		snap.deadline = time.Now().Add(opt.ttl)
	}
	return snap
}

// sameProxies reports whether two slices share the same backing array and
// length. GetProxies returns its cached slice unchanged while the provider
// version is stable, and a fresh slice on any refresh, so this is the cache
// invalidation key.
func sameProxies(a, b []C.Proxy) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// firstAllowed picks the first qualified node from an already-wrapped list.
func firstAllowed(wrapped []C.Proxy, url string) C.Proxy {
	for _, proxy := range wrapped {
		if proxy.AliveForTestUrl(url) {
			if w, ok := proxy.(delayFilterProxy); ok {
				return w.Proxy
			}
			return proxy
		}
	}
	return nil
}

// withDelayFilter decorates a strategyFn with the delay filter.
//
// The wrapped slice and top-K ranking are cached; only the liveness/limit
// predicate reads delay data live on every dispatch. When no node qualifies:
// strict returns the group's empty-fallback, otherwise the original strategy
// runs on the raw proxies (upstream behavior).
func withDelayFilter(next strategyFn, opt delayFilterOption) strategyFn {
	if !opt.enabled() {
		return next
	}
	if opt.lowestCount > 0 && opt.ttl <= 0 {
		opt.ttl = defaultLowestDelayTTL
	}

	var cache atomic.Pointer[delayFilterSnapshot]

	return func(proxies []C.Proxy, metadata *C.Metadata, touch bool) C.Proxy {
		if len(proxies) == 0 {
			return next(proxies, metadata, touch)
		}
		// GetProxies returns [emptyFallback] when the group itself is empty;
		// that placeholder is not subject to the delay filter.
		if len(proxies) == 1 && proxies[0] == opt.emptyFallback {
			return next(proxies, metadata, touch)
		}

		snap := cache.Load()
		expired := false
		if opt.lowestCount > 0 && snap != nil && !time.Now().Before(snap.deadline) {
			expired = true
		}
		if snap == nil || expired || !sameProxies(snap.src, proxies) {
			snap = newDelayFilterSnapshot(opt, proxies)
			cache.Store(snap)
		}

		chosen := next(snap.wrapped, metadata, touch)
		w, ok := chosen.(delayFilterProxy)
		if !ok {
			return chosen
		}
		if w.AliveForTestUrl(opt.url) {
			return w.Proxy
		}

		// The strategy fell back to an unqualified node. Still prefer a
		// qualified one if the strategy's own fallback skipped it (sticky
		// sessions gives up after a few hashes and returns proxies[0]).
		if qualified := firstAllowed(snap.wrapped, opt.url); qualified != nil {
			return qualified
		}
		if opt.strict {
			return opt.emptyFallback
		}
		// No node qualifies: run the original strategy on the raw proxies,
		// matching upstream behavior.
		return next(proxies, metadata, touch)
	}
}
