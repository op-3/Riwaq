// Package limit counts requests in Valkey, in fixed windows, so that guessing meeting codes, making guest passes
// or opening connections in bulk is refused with 429 before it costs anything.
package limit

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"riwaq/common/httpx"
)

// Rule is how many requests one key may make in a window.
type Rule struct {
	Name   string
	Max    int64
	Window time.Duration
}

var (
	Lookup = Rule{"lookup", 120, time.Minute} // meeting codes looked up, per person, or per address for guests
	Guest  = Rule{"guest", 60, time.Minute}   // guest passes made, per address: a whole company of guests may share one
	Ticket = Rule{"ticket", 30, time.Minute}  // live connections opened, per person
	Create = Rule{"create", 60, time.Hour}    // meetings created, per person
	Probe  = Rule{"probe", 20, time.Minute}   // network measurements, per person
)

var ErrTooMany = httpx.E(http.StatusTooManyRequests, "rate_limited", "Too many attempts. Wait a minute and try again.")

type Limiter struct {
	KV valkey.Client
	// Off turns counting off (tests).
	Off bool
}

// Allow counts one request for key under rule and refuses it when the window is full. When Valkey can't be
// reached the request is allowed: a counter that is down must not take meetings down with it.
func (l *Limiter) Allow(ctx context.Context, rule Rule, key string) error {
	if l == nil || l.Off {
		return nil
	}
	window := time.Now().UnixNano() / int64(rule.Window)
	k := "riwaq:meet:limit:" + rule.Name + ":" + key + ":" + strconv.FormatInt(window, 36)
	res := l.KV.DoMulti(ctx,
		l.KV.B().Incr().Key(k).Build(),
		l.KV.B().Expire().Key(k).Seconds(int64(rule.Window/time.Second)+1).Build())
	n, err := res[0].AsInt64()
	if err != nil {
		return nil
	}
	if n > rule.Max {
		return ErrTooMany
	}
	return nil
}

// ClientIP is the address a request came from. X-Forwarded-For is believed only as far as the proxies the
// installation names wrote it (as in Admin).
func ClientIP(r *http.Request, proxies []netip.Prefix) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip, _ := netip.ParseAddr(host)
	ip = ip.Unmap()
	ours := func(a netip.Addr) bool {
		for _, p := range proxies {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && ours(ip); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = next.Unmap()
	}
	return ip
}
