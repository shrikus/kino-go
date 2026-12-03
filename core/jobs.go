package core

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Jobs runs periodic background tasks; a failing or panicking job is logged and keeps its schedule.
type Jobs struct {
	log     *slog.Logger
	mu      sync.Mutex
	pending []job
	ctx     context.Context
	wg      sync.WaitGroup
}

type job struct {
	name  string
	every time.Duration
	delay time.Duration
	fn    func(ctx context.Context) error
}

// Every runs fn every interval, the first time after delay. Jobs added before the server starts begin with it.
func (j *Jobs) Every(name string, every, delay time.Duration, fn func(ctx context.Context) error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	jb := job{name, every, delay, fn}
	if j.ctx == nil {
		j.pending = append(j.pending, jb)
		return
	}
	j.run(jb)
}

func (j *Jobs) start(ctx context.Context) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ctx = ctx
	for _, jb := range j.pending {
		j.run(jb)
	}
	j.pending = nil
}

func (j *Jobs) run(jb job) {
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		t := time.NewTimer(jb.delay)
		defer t.Stop()
		for {
			select {
			case <-j.ctx.Done():
				return
			case <-t.C:
			}
			j.once(jb)
			t.Reset(jb.every)
		}
	}()
}

func (j *Jobs) once(jb job) {
	defer func() {
		if p := recover(); p != nil {
			j.log.Error("job panic", "job", jb.name, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	start := time.Now()
	if err := jb.fn(j.ctx); err != nil && j.ctx.Err() == nil {
		j.log.Warn("job failed", "job", jb.name, "err", err)
		return
	}
	j.log.Debug("job done", "job", jb.name, "ms", time.Since(start).Milliseconds())
}

func (j *Jobs) wait() { j.wg.Wait() }
