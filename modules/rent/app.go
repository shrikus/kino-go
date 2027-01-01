package rent

// What the bot's mini app shows of the rental (modules/telegram/app.go): a person's term and the plans, and for the
// admins — how it sells.

import (
	"context"
	"strconv"

	"kino-go/modules/telegram"
)

func (s seller) Window(ctx context.Context, user string) *telegram.Window {
	m := s.m
	site := m.site(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.terms[user]
	selling := m.sale.On && len(m.servers) > 0
	if !selling && !(user != "" && t.active()) {
		return nil
	}
	out := &telegram.Window{Plans: []telegram.WindowPlan{}, Streams: defStreams, IPs: defIPs}
	if user != "" {
		out.Until = t.Until
		if t.active() {
			out.Active, out.Trial, out.Streams, out.IPs = true, t.trial(), t.Streams, t.IPs
		}
	}
	if !selling {
		return out
	}
	list, why := m.plans(user)
	if out.Why = why; why != "" && !t.active() { // nothing can be taken now, but what it costs is no secret
		list = m.sale.Plans
	}
	for _, p := range list {
		x := telegram.WindowPlan{Days: p.Days, Period: period(p.Days)}
		if r := m.sale.card(p); m.sale.roubled() && r > 0 {
			x.Price = strconv.Itoa(r) + " ₽"
			if m.sale.cards && site != "" && why == "" {
				x.Pay = site + "/rent/pay?days=" + strconv.Itoa(p.Days)
			}
		}
		if m.stars() {
			x.Stars = p.Stars
		}
		out.Plans = append(out.Plans, x)
	}
	if id := idOf(user); m.sale.TryDays > 0 && why == "" && (user == "" || id != 0 && !m.tried(ctx, user, id)) {
		out.Try = period(m.sale.TryDays)
	}
	return out
}

func (s seller) Try(ctx context.Context, user string) error { return s.m.try(ctx, user) }

func (s seller) Sums(ctx context.Context) (*telegram.Sums, error) {
	m := s.m
	out := &telegram.Sums{Last: []telegram.Sum{}}
	m.mu.Lock()
	if len(m.servers) == 0 && len(m.terms) == 0 {
		m.mu.Unlock()
		return nil, nil
	}
	for _, t := range m.terms {
		if t.active() {
			out.Rented++
			if t.trial() {
				out.Trials++
			}
		}
	}
	for id, x := range m.servers {
		if x.On {
			out.Servers++
			if m.alive(id) {
				out.Alive++
			}
		}
	}
	m.mu.Unlock()
	list, stars, roubles, err := m.payments(ctx)
	if err != nil {
		return nil, err
	}
	out.Stars, out.Roubles = stars, roubles
	for _, p := range list {
		if p.Refunded != 0 {
			continue
		}
		x := telegram.Sum{User: p.User, For: period(p.Days), At: p.At, Sum: strconv.Itoa(p.Stars) + " ⭐"}
		if p.Roubles > 0 {
			x.Sum = strconv.Itoa(p.Roubles) + " ₽"
		}
		if out.Last = append(out.Last, x); len(out.Last) == 5 {
			break
		}
	}
	return out, nil
}
