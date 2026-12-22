package kanidm

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"time"
)

// Certificate describes what a server presented.
type Certificate struct {
	Names    []string // host names and addresses it is valid for
	Issuer   string
	Expires  time.Time
	Verified bool // it chains to a trusted root and names the host
}

// Certificate returns the certificate of the server that last answered; false
// before any answer over TLS.
func (c *Client) Certificate() (Certificate, bool) {
	c.route.mu.Lock()
	defer c.route.mu.Unlock()
	if c.route.cert == nil {
		return Certificate{}, false
	}
	return *c.route.cert, true
}

// IsCertificateError reports whether err means the server's certificate was
// refused.
func IsCertificateError(err error) bool {
	var v *tls.CertificateVerificationError
	var u x509.UnknownAuthorityError
	var h x509.HostnameError
	var i x509.CertificateInvalidError
	return errors.As(err, &v) || errors.As(err, &u) || errors.As(err, &h) || errors.As(err, &i)
}

// certificate reads the leaf out of an answer; nil without TLS.
func certificate(resp *http.Response) *Certificate {
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return nil
	}
	leaf := resp.TLS.PeerCertificates[0]
	names := append([]string(nil), leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	issuer := leaf.Issuer.CommonName
	if len(leaf.Issuer.Organization) > 0 && leaf.Issuer.Organization[0] != issuer {
		if issuer != "" {
			issuer += ", "
		}
		issuer += leaf.Issuer.Organization[0]
	}
	return &Certificate{
		Names:    names,
		Issuer:   issuer,
		Expires:  leaf.NotAfter,
		Verified: len(resp.TLS.VerifiedChains) > 0,
	}
}
