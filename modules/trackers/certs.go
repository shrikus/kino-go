package trackers

// A site's own trusted certificates, besides the system's: for a site that serves its certificate without the
// intermediate that signed it (Torrent.by: Let's Encrypt's YE2). Browsers fetch the missing one themselves; Go does
// not. certs/lencr-y.pem: Let's Encrypt's generation Y intermediates and its roots YE and YR as cross-signed by ISRG
// Root X2 and X1 (in every system's trust). The check itself stays on.

import (
	"crypto/x509"
	"embed"
	"fmt"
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
