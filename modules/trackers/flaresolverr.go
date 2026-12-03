package trackers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// flareSolverr solves Cloudflare challenges in a real browser (FlareSolverr service next to kino).
// We only take the clearance cookies and the browser's User-Agent; all requests then go directly.
type flareSolverr struct {
	url string
}

func (f *flareSolverr) solve(ctx context.Context, target string) ([]*http.Cookie, string, error) {
	body, _ := json.Marshal(map[string]any{"cmd": "request.get", "url": target, "maxTimeout": 60000})
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(f.url, "/")+"/v1", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("flaresolverr: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Status   string `json:"status"`
		Message  string `json:"message"`
		Solution struct {
			Status    int    `json:"status"`
			UserAgent string `json:"userAgent"`
			Cookies   []struct {
				Name   string  `json:"name"`
				Value  string  `json:"value"`
				Path   string  `json:"path"`
				Expiry float64 `json:"expiry"`
			} `json:"cookies"`
		} `json:"solution"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, "", fmt.Errorf("flaresolverr: %w", err)
	}
	if out.Status != "ok" {
		return nil, "", fmt.Errorf("flaresolverr: %s", out.Message)
	}
	var cookies []*http.Cookie
	for _, c := range out.Solution.Cookies {
		ck := &http.Cookie{Name: c.Name, Value: c.Value, Path: c.Path}
		if ck.Path == "" {
			ck.Path = "/"
		}
		if c.Expiry > 0 {
			ck.Expires = time.Unix(int64(c.Expiry), 0)
		}
		cookies = append(cookies, ck)
	}
	if out.Solution.UserAgent == "" {
		return nil, "", fmt.Errorf("flaresolverr: no user agent in the solution")
	}
	return cookies, out.Solution.UserAgent, nil
}
