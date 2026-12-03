package supa

// Supabase's accounts (GoTrue, /auth/v1/): a KinoGo signs in with its account (login and password, kino-db hands
// them out) and goes with the account's token, renewed before it runs out; kino-db makes and drops the accounts
// (its service key) and checks a token a KinoGo comes to it with.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Domain: an account's e-mail is its login at this domain (GoTrue wants an e-mail; nobody mails it)
const Domain = "kinogo.local"

// Email: the account's e-mail as typed (an older account's bare name -> name@kinogo.local)
func Email(login string) string {
	login = strings.ToLower(strings.TrimSpace(login))
	if strings.Contains(login, "@") {
		return login
	}
	return login + "@" + Domain
}

// ErrLogin: the login or the password refused
var ErrLogin = errors.New("master database: login or password refused")

type session struct {
	mu       sync.Mutex
	email    string
	password string
	access   string
	refresh  string
	until    time.Time
}

type tokenAnswer struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int    `json:"expires_in"`
}

// Login: a client going with the account's token (signed in at the first request, renewed before it runs out)
func Login(base, anonKey, login, password string) *Client {
	c := New(base, anonKey)
	s := &session{email: Email(login), password: password}
	c.token = func(ctx context.Context) (string, error) { return s.get(ctx, c) }
	return c
}

func (s *session) get(ctx context.Context, c *Client) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && time.Until(s.until) > time.Minute {
		return s.access, nil
	}
	var a tokenAnswer
	err := errors.New("no session")
	if s.refresh != "" {
		err = c.auth(ctx, http.MethodPost, "token?grant_type=refresh_token", c.key, map[string]string{"refresh_token": s.refresh}, &a)
	}
	if err != nil {
		if err = c.auth(ctx, http.MethodPost, "token?grant_type=password", c.key,
			map[string]string{"email": s.email, "password": s.password}, &a); err != nil {
			var e Error
			if errors.As(err, &e) && (e.Status == 400 || e.Status == 401) {
				return "", ErrLogin
			}
			return "", err
		}
	}
	s.access, s.refresh = a.Access, a.Refresh
	s.until = time.Now().Add(time.Duration(a.ExpiresIn) * time.Second)
	return s.access, nil
}

// Token: the account's access token now (a replica hands it to kino-db); "" — not a signed-in client
func (c *Client) Token(ctx context.Context) (string, error) {
	if c.token == nil {
		return "", nil
	}
	return c.token(ctx)
}

func (c *Client) auth(ctx context.Context, method, path, bearer string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/auth/v1/"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("apikey", c.key)
	req.Header.Set("Authorization", "Bearer "+bearer)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Msg  string `json:"msg"`
			Desc string `json:"error_description"`
			Mess string `json:"message"`
		}
		json.Unmarshal(data, &e)
		msg := e.Msg + e.Desc + e.Mess
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return Error{resp.StatusCode, msg}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// User: an account as GoTrue lists it
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	LastSign  time.Time `json:"last_sign_in_at"`
}

// Login: the account's login (its e-mail without our domain)
func (u User) Login() string { return strings.TrimSuffix(u.Email, "@"+Domain) }

// CreateUser: a new account, confirmed (the service key)
func (c *Client) CreateUser(ctx context.Context, login, password string) (User, error) {
	var u User
	err := c.auth(ctx, http.MethodPost, "admin/users", c.key, map[string]any{"email": Email(login), "password": password,
		"email_confirm": true}, &u)
	return u, err
}

// Users: every account (the service key)
func (c *Client) Users(ctx context.Context) ([]User, error) {
	var all []User
	for page := 1; page <= 100; page++ {
		var out struct {
			Users []User `json:"users"`
		}
		if err := c.auth(ctx, http.MethodGet, fmt.Sprintf("admin/users?page=%d&per_page=200", page), c.key, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Users...)
		if len(out.Users) < 200 {
			break
		}
	}
	return all, nil
}

// DeleteUser: an account gone (the service key)
func (c *Client) DeleteUser(ctx context.Context, id string) error {
	return c.auth(ctx, http.MethodDelete, "admin/users/"+url.PathEscape(id), c.key, nil, nil)
}

// SetPassword: an account's new password (the service key)
func (c *Client) SetPassword(ctx context.Context, id, password string) error {
	return c.auth(ctx, http.MethodPut, "admin/users/"+url.PathEscape(id), c.key, map[string]string{"password": password}, nil)
}

// Check: the account a token is of (false: no such, or run out) — asked of GoTrue, the answer kept a few minutes
func (c *Client) Check(ctx context.Context, token string) (User, bool) {
	checks.mu.Lock()
	if e, ok := checks.m[token]; ok && time.Now().Before(e.until) {
		checks.mu.Unlock()
		return e.u, e.ok
	}
	checks.mu.Unlock()
	var u User
	err := c.auth(ctx, http.MethodGet, "user", token, nil, &u)
	var e Error
	if err != nil && !errors.As(err, &e) {
		return User{}, false // GoTrue not reached: not noted, asked again next time
	}
	ok := err == nil && u.ID != ""
	keep := 5 * time.Minute
	if !ok {
		keep = time.Minute
	}
	checks.mu.Lock()
	if len(checks.m) > 10000 {
		checks.m = map[string]checked{}
	}
	checks.m[token] = checked{u, ok, time.Now().Add(keep)}
	checks.mu.Unlock()
	return u, ok
}

type checked struct {
	u     User
	ok    bool
	until time.Time
}

var checks = struct {
	mu sync.Mutex
	m  map[string]checked
}{m: map[string]checked{}}
