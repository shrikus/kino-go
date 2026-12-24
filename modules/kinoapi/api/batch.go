package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

// GETs made at one moment (a card's parts, the home rows, the series' next episodes) go to the master as one:
//
//	POST /api/v1/kinogo/batch {"paths": ["/api/v1/titles/by/tmdb/550?type=movie", …]}
//
// It answers with a line of JSON a path, each as soon as it is ready:
// {"i": 0, "status": 200, "body": …}. A quick answer does not wait for a slow one.

const (
	batchPath = "/api/v1/kinogo/batch"
	batchMax  = 20
)

// batchWindow: how long the first request waits for others to go with it
var batchWindow = 10 * time.Millisecond

// batched: the GETs that may go together
func batched(path string) bool {
	for _, p := range []string{"titles/", "tv/", "people", "releases/calendar", "collections/", "kinogo/tmdb/"} {
		if strings.HasPrefix(path, "/api/v1/"+p) {
			return true
		}
	}
	return false
}

// waveMax: two batches — the master works on no more of a caller's at once
const waveMax = 2 * batchMax

// Waves: do(0) … do(n-1), each a read of the master, in waves that go as full batches. A few at a time, the next as one
// ends, sent every read by itself: 100 titles took 22 requests instead of 5
func Waves(n int, do func(i int)) {
	for from := 0; from < n; from += waveMax {
		var wg sync.WaitGroup
		for i := from; i < min(from+waveMax, n); i++ {
			wg.Go(func() { do(i) })
		}
		wg.Wait()
	}
}

// reply: an answer of the master, or why there is none
type reply struct {
	status int
	header http.Header
	data   []byte
	err    error
}

type job struct {
	ctx  context.Context
	path string     // with its query
	done chan reply // holds one
}

type batch struct {
	mu      sync.Mutex
	pending []*job
	sending bool // a send is on its way to take the pending ones
}

// together: the request's answer out of a batch
func (w *way) together(ctx context.Context, path string) reply {
	b := &w.batch
	j := &job{ctx, path, make(chan reply, 1)}
	b.mu.Lock()
	b.pending = append(b.pending, j)
	if !b.sending {
		b.sending = true
		go w.sendBatch(batchWindow)
	}
	b.mu.Unlock()
	select {
	case r := <-j.done:
		return r
	case <-ctx.Done():
		return reply{err: noAnswer{"kinoapi не ответил вовремя", ctx.Err()}}
	}
}

// sendBatch: takes what has gathered once its turn comes (the longer the wait, the more goes together) and sends it
func (w *way) sendBatch(window time.Duration) {
	time.Sleep(window)
	w.pace.wait(context.Background())
	b := &w.batch
	b.mu.Lock()
	var jobs []*job
	for len(b.pending) > 0 && len(jobs) < batchMax {
		if j := b.pending[0]; j.ctx.Err() == nil {
			jobs = append(jobs, j)
		}
		b.pending = b.pending[1:]
	}
	if b.sending = len(b.pending) > 0; b.sending {
		go w.sendBatch(0)
	}
	b.mu.Unlock()
	if len(jobs) == 0 {
		return
	}

	// nobody waits any more: the batch is dropped
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	go func() {
		for _, j := range jobs {
			select {
			case <-j.ctx.Done():
			case <-ctx.Done():
				return
			}
		}
		cancel()
	}()

	var ask struct {
		Paths []string `json:"paths"`
	}
	for _, j := range jobs {
		ask.Paths = append(ask.Paths, j.path)
	}
	told := make([]bool, len(jobs))
	rest := func(r reply) {
		for i, j := range jobs {
			if !told[i] {
				j.done <- r
			}
		}
	}
	data, err := json.Marshal(ask)
	if err != nil {
		rest(reply{err: err})
		return
	}
	start := time.Now()
	resp, err := w.do(ctx, http.MethodPost, batchPath, data)
	if err != nil {
		rest(reply{err: err})
		return
	}
	defer resp.Body.Close()
	defer func() { core.NoteCall("kinoapi "+batchPath, time.Since(start)) }()
	if resp.StatusCode != http.StatusOK { // a refusal of the key, too many requests, a restart: everybody's answer
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		status := resp.StatusCode
		if status == http.StatusNotFound { // the call is not there, which says nothing of the titles asked for
			status = http.StatusNotImplemented
		}
		rest(reply{status: status, header: resp.Header, data: data})
		return
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 2*maxBody))
	for {
		var line struct {
			I      *int            `json:"i"`
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		if dec.Decode(&line) != nil {
			break
		}
		if line.I == nil || *line.I < 0 || *line.I >= len(jobs) || told[*line.I] || line.Status == 0 {
			continue
		}
		i := *line.I
		told[i] = true
		jobs[i].done <- reply{status: line.Status, header: http.Header{}, data: bytes.Clone(line.Body)}
	}
	rest(reply{err: noAnswer{"kinoapi: ответ оборвался", io.ErrUnexpectedEOF}})
}
