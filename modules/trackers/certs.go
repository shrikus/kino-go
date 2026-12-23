package trackers

// A site's own trusted certificates, besides the system's: for a site that serves its certificate without the
// intermediate that signed it (Torrent.by: Let's Encrypt's YE2). Chrome fetches the missing one itself; Go and
// Firefox do not. certs/lencr-y.pem: Let's Encrypt's generation Y intermediates and its roots YE and YR as cross-signed by ISRG
// Root X2 and X1 (in every system's trust). The check itself stays on.

import (
	"context"
	"crypto/x509"
	"embed"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

//go:embed certs/*.pem
var certFiles embed.FS

// siteRoots: the system's roots and the file's certificates
func siteRoots(name string) (*x509.CertPool, error) {
	pem, err := certFiles.ReadFile("certs/" + name)
	if err != nil {
		return nil, fmt.Errorf("certificates %q: %w", name, err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("certificates %q: none in the file", name)
	}
	return pool, nil
}

// profileCerts puts the file's certificates into a new Firefox profile's database (certutil: libnss3-tools), given no
// trust of their own: only links between the site's certificate and a root Firefox trusts already
func profileCerts(ctx context.Context, dir, name string) error {
	rest, err := certFiles.ReadFile("certs/" + name)
	if err != nil {
		return fmt.Errorf("certificates %q: %w", name, err)
	}
	path, err := exec.LookPath("certutil")
	if err != nil {
		return errors.New("no certutil (the package libnss3-tools)")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	run := func(args ...string) error {
		if out, err := exec.CommandContext(ctx, path, append(args, "-d", "sql:"+dir)...).CombinedOutput(); err != nil {
			return fmt.Errorf("certutil: %w: %.200s", err, out)
		}
		return nil
	}
	if err := run("-N", "--empty-password"); err != nil {
		return err
	}
	file := filepath.Join(dir, "site-ca.pem")
	defer os.Remove(file)
	for n := 1; ; n++ {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			return nil
		}
		if err := os.WriteFile(file, pem.EncodeToMemory(b), 0o600); err != nil {
			return err
		}
		if err := run("-A", "-n", fmt.Sprintf("site-ca-%d", n), "-t", ",,", "-i", file); err != nil {
			return err
		}
	}
}
