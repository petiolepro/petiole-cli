package api

import (
	"context"
	"sync"
	"time"
)

// Pacer spaces a client's requests to stay under the API's requests a
// minute, which an organisation's keys and users share. It is a bucket
// of Burst requests that refills one each Every, as the API's own is.
type Pacer struct {
	// Every is the time one request takes to come back to the bucket.
	Every time.Duration
	// Burst is how many requests may go at once; one when 0.
	Burst int

	mu sync.Mutex
	// full is when the bucket would be full again (the theoretical
	// arrival time of the generic cell rate algorithm).
	full time.Time
}

// Wait waits until a request may go, and takes it from the bucket.
func (p *Pacer) Wait(ctx context.Context) error {
	p.mu.Lock()
	now := time.Now()
	full := p.full
	if full.Before(now) {
		full = now
	}
	at := full.Add(-time.Duration(p.burst()-1) * p.Every)
	p.full = full.Add(p.Every)
	p.mu.Unlock()

	wait := at.Sub(now)
	if wait <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Hold makes every request wait d from now, as a 429 asks.
func (p *Pacer) Hold(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if full := time.Now().Add(d + time.Duration(p.burst()-1)*p.Every); full.After(p.full) {
		p.full = full
	}
}

func (p *Pacer) burst() int {
	return max(p.Burst, 1)
}
