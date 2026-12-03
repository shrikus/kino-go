// Package supa: PostgREST (Supabase's REST gateway) as KinoGo talks to its master database — its functions (RPC) and,
// with the service key (kino-db), its tables. The master database is ours, not a third-party site: a plain
// client, no Session.
package supa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"kino-go/core"
)

// Client: the master database at an address, with a key
type Client struct {
	base string // https://db.example.com (Supabase's gateway): /rest/v1/ under it
	key  string // the anon key (a replica) or the service key (the master)
	hc   *http.Client
	// token: a signed-in account's access token in place of the key (a replica: Login); nil — the key itself
	token func(ctx context.Context) (string, error)
}

// New: the master database at base (its gateway) with key (anon, or service)
func New(base, key string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), key: key, hc: &http.Client{Timeout: 2 * time.Minute}}
}

// Error: PostgREST's answer to a request it refused
type Error struct {
	Status  int
	Message string
}

func (e Error) Error() string {
	return fmt.Sprintf("master database: HTTP %d: %s", e.Status, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, body any, prefer string, out any) error {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case json.RawMessage:
		rd = bytes.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(j)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/rest/v1/"+path, rd)
	if err != nil {
		return err
	}
	bearer := c.key
	if c.token != nil {
		if bearer, err = c.token(ctx); err != nil {
			return err
		}
	}
	req.Header.Set("apikey", c.key)
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/json")
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}
	start := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	core.NoteCall("master "+method+" "+strings.SplitN(path, "?", 2)[0], time.Since(start))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(data))
			if len(e.Message) > 300 {
				e.Message = e.Message[:300]
			}
		}
		return Error{resp.StatusCode, e.Message}
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

// RPC: a database function, its arguments by name
func (c *Client) RPC(ctx context.Context, fn string, args any, out any) error {
	return c.do(ctx, http.MethodPost, "rpc/"+fn, args, "", out)
}

// Upsert: rows into a table, a row of the same key replaced (the service key)
func (c *Client) Upsert(ctx context.Context, table, onConflict string, rows any) error {
	return c.do(ctx, http.MethodPost, table+"?on_conflict="+onConflict, rows, "resolution=merge-duplicates,return=minimal", nil)
}

// Get: a GET under /rest/v1/ (a table with its filters)
func (c *Client) Get(ctx context.Context, pathQuery string, out any) error {
	return c.do(ctx, http.MethodGet, pathQuery, nil, "", out)
}

// Delete: a table's rows by filters (the service key)
func (c *Client) Delete(ctx context.Context, pathQuery string) error {
	return c.do(ctx, http.MethodDelete, pathQuery, nil, "return=minimal", nil)
}
