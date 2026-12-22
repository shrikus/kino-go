package rent

// Watching over the servers: their certificates (the server's own Caddy renews them; here it is checked that it did)
// and whether they answer. What goes wrong is said to the admins in Telegram, once, and when it is right again.

import (
	"context"
	"crypto/tls"
	"net"
	"net/url"
	"time"

	"kino-go/modules/telegram"
)

// certSoon: Let's Encrypt's are renewed a month before their end: less than this left means that did not work
const certSoon = 14 * 24 * time.Hour

type cert struct {
	Until int64  `json:"until,omitempty"` // valid to
	Error string `json:"error,omitempty"` // a visitor's program would refuse it
	Soon  bool   `json:"soon,omitempty"`

	at    time.Time
	fails int // errors in a row: one may be a passing one, at the second nobody is sent there
}

// due: a good one is looked at every 6 hours, a bad one every 5 minutes, a new server's at once
func (c cert) due() bool {
	if c.Error != "" {
		return time.Since(c.at) >= 5*time.Minute
	}
	return time.Since(c.at) >= 6*time.Hour
}

// checkCert: the server's certificate as a viewer's program sees it — the chain, the name, the dates
var checkCert = func(ctx context.Context, raw string) cert {
	u, err := url.Parse(raw)
	if err != nil {
		return cert{Error: err.Error()}
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := (&tls.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return cert{Error: err.Error()}
	}
	defer c.Close()
	end := c.(*tls.Conn).ConnectionState().PeerCertificates[0].NotAfter
	return cert{Until: end.Unix(), Soon: time.Until(end) < certSoon}
}

func (m *Module) watchCerts(ctx context.Context) error {
	m.mu.Lock()
	list := []server{}
	for _, s := range m.servers {
		if s.On && m.certs[s.ID].due() {
			list = append(list, s)
		}
	}
	m.mu.Unlock()
	for _, s := range list {
		c := checkCert(ctx, s.URL)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.at = time.Now()
		m.mu.Lock()
		was := m.certs[s.ID]
		if c.Error != "" {
			c.fails = was.fails + 1
		}
		if m.servers[s.ID].URL == s.URL { // not dropped or moved meanwhile
			m.certs[s.ID] = c
		}
		m.mu.Unlock()
		switch {
		case c.fails == 2:
			telegram.TellAdmins(ctx, "Сервер аренды «"+s.Name+"»: https не работает. "+c.Error)
		case c.Error != "":
		case c.Soon && !was.Soon:
			telegram.TellAdmins(ctx, "Сервер аренды «"+s.Name+"»: сертификат не продлился сам и закончится "+day(c.Until)+". Посмотрите на сервере: docker compose logs caddy")
		case !c.Soon && (was.Soon || was.fails >= 2):
			telegram.TellAdmins(ctx, "Сервер аренды «"+s.Name+"»: https снова в порядке, сертификат до "+day(c.Until)+".")
		}
	}
	return nil
}

// watchServers: a server silent for 5 minutes, or with its TorrServer down for as long
func (m *Module) watchServers(ctx context.Context) error {
	var words []string
	m.mu.Lock()
	for id, s := range m.servers {
		if !s.On || m.alive(id) {
			if m.downSince[id].told {
				words = append(words, "Сервер аренды «"+s.Name+"» снова работает.")
			}
			delete(m.downSince, id)
			continue
		}
		d := m.downSince[id]
		if d.at.IsZero() {
			d.at = time.Now()
		}
		if _, ever := m.seen[id]; ever && !d.told && time.Since(d.at) >= 5*time.Minute {
			d.told = true
			words = append(words, "Сервер аренды «"+s.Name+"» не отвечает больше 5 минут.")
		}
		m.downSince[id] = d
	}
	m.mu.Unlock()
	for _, w := range words {
		telegram.TellAdmins(ctx, w)
	}
	return nil
}

type down struct {
	at   time.Time
	told bool
}
