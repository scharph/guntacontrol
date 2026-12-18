// Package service polls the boiler and keeps the latest snapshot in memory, fanning
// each successful poll out to registered sinks (history, Loxone UDP, …).
package service

import (
	"context"
	"sync"
	"time"

	"guntacontrol/internal/boiler"
)

// Source is a backend that can return the current set of channel values.
type Source interface {
	Poll(ctx context.Context) ([]boiler.Value, error)
}

// SampleSink receives each successful poll for recording or forwarding.
type SampleSink interface {
	Add(ts time.Time, vals []boiler.Value)
}

// FailureSink is optionally implemented by a SampleSink that wants to know about
// failed polls (e.g. the Loxone UDP push, to report online=0 right away).
type FailureSink interface {
	Fail(ts time.Time)
}

// Poller periodically fetches channel data from a Source and keeps the latest snapshot.
type Poller struct {
	src      Source
	interval time.Duration
	sinks    []SampleSink

	mu     sync.RWMutex
	snap   boiler.Snapshot
	lastOK time.Time
}

func NewPoller(src Source, interval time.Duration) *Poller {
	return &Poller{src: src, interval: interval}
}

// AddSink registers a sink to receive every successful poll.
func (p *Poller) AddSink(s SampleSink) {
	if s != nil {
		p.sinks = append(p.sinks, s)
	}
}

// Snapshot returns a copy of the latest snapshot.
func (p *Poller) Snapshot() boiler.Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snap
}

// LastSuccess returns the time of the last successful poll (zero if none yet).
func (p *Poller) LastSuccess() time.Time {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.lastOK
}

// Run polls until ctx is cancelled. It does one poll immediately, then on the ticker.
func (p *Poller) Run(ctx context.Context) {
	p.pollOnce(ctx)
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.pollOnce(ctx)
		}
	}
}

func (p *Poller) pollOnce(ctx context.Context) {
	vals, err := p.src.Poll(ctx)
	if err != nil {
		now := time.Now()
		p.store(boiler.Snapshot{Updated: now, Err: err.Error()})
		for _, sink := range p.sinks {
			if f, ok := sink.(FailureSink); ok {
				f.Fail(now)
			}
		}
		return
	}
	now := time.Now()
	p.mu.Lock()
	p.snap = boiler.Snapshot{Updated: now, Values: vals}
	p.lastOK = now
	p.mu.Unlock()
	for _, sink := range p.sinks {
		sink.Add(now, vals)
	}
}

func (p *Poller) store(s boiler.Snapshot) {
	p.mu.Lock()
	p.snap = s
	p.mu.Unlock()
}
