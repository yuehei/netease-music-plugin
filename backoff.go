package main

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
)

const (
	mirrorCooldownSeconds int64 = 60
	maxRetrySeconds       int64 = 3600
)

// Navidrome's metadata agent reads this token even in wrapped plugin errors.
type throttleErr struct{ seconds int64 }

func (e *throttleErr) Error() string {
	return fmt.Sprintf("agent(retry_later:%d)", e.seconds)
}

func retryAfterSeconds(headers map[string]string, now time.Time) int64 {
	for k, v := range headers {
		if !strings.EqualFold(k, "Retry-After") {
			continue
		}
		v = strings.TrimSpace(v)
		if seconds, err := strconv.ParseInt(v, 10, 64); err == nil && seconds > 0 {
			return min(seconds, maxRetrySeconds)
		}
		if date, err := time.Parse(time.RFC1123, v); err == nil && date.After(now) {
			return min(date.Unix()-now.Unix(), maxRetrySeconds)
		}
	}
	return mirrorCooldownSeconds
}

// Base paths can contain private tokens. Keep them out of host cache keys.
func mirrorKey(endpoint string) string {
	return fmt.Sprintf("mirror:%x", sha256.Sum256([]byte(endpoint)))
}

// A positive cache value is a rate-limit deadline. Zero means a transient
// failure: allow one probe if every remaining mirror has a transient fault.
type mirrorPlan struct {
	ready    []string
	limited  int
	earliest int64
}

func (p *mirrorPlan) limit(deadline int64) {
	p.limited++
	if p.earliest == 0 || deadline < p.earliest {
		p.earliest = deadline
	}
}

func planMirrors(endpoints []string, now int64) mirrorPlan {
	var p mirrorPlan
	var probe string
	for _, ep := range endpoints {
		until, ok, err := host.CacheGetInt(mirrorKey(ep))
		switch {
		case err != nil || !ok:
			p.ready = append(p.ready, ep)
		case until > now:
			p.limit(until)
		case until == 0:
			if probe == "" {
				probe = ep
			}
		default:
			p.ready = append(p.ready, ep)
		}
	}
	if len(p.ready) == 0 && probe != "" {
		p.ready = []string{probe}
	}
	return p
}
