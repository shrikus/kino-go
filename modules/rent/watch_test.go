package rent

import (
	"context"
	"testing"
	"time"

	"kino-go/core"
)

func TestWatchCerts(t *testing.T) {
	m, _ := shop(t)
	asked, answer, was := 0, cert{Error: "refused"}, checkCert
	checkCert = func(context.Context, string) cert { asked++; return answer }
	t.Cleanup(func() { checkCert = was })
	look := func(ago time.Duration) cert {
		c := m.certs[1]
		c.at = c.at.Add(-ago)
		m.certs[1] = c
		if err := m.watchCerts(context.Background()); err != nil {
			t.Fatal(err)
		}
		return m.certs[1]
	}
	if c := look(0); asked != 1 || c.fails != 1 {
		t.Fatal("a new server is looked at at once", asked, c)
	}
	if look(2 * time.Minute); asked != 1 {
		t.Fatal("too soon")
	}
	if c := look(4 * time.Minute); asked != 2 || c.fails != 2 || m.alive(1) {
		t.Fatal("a bad one again in 5 minutes, and nobody is sent there", asked, c)
	}
	answer = cert{Until: 1}
	if c := look(time.Hour); asked != 3 || c.fails != 0 || c.Error != "" || !m.alive(1) {
		t.Fatal(c)
	}
	if look(time.Hour); asked != 3 {
		t.Fatal("a good one rests")
	}
	// moved: the new address at once
	call(t, m.handleSetServer, core.Viewer{Name: "boss", Admin: true}, map[string]string{"id": "1"}, `{"url":"https://ts9.example.com"}`, "", 200)
	if look(0); asked != 4 {
		t.Fatal("moved and not looked at")
	}
}
