package app

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

const certificatesTitle = "Certificates"

// certificateLimit is far above what one certificate in PEM takes.
const certificateLimit = 64 << 10

// certificateItem is the row of a certificate. One that does not parse is still
// listed, so that it can be removed.
func certificateItem(c kanidm.ClientCertificate) item {
	cert, err := parseCertificate([]byte(c.PEM))
	if err != nil {
		return item{c.UUID, []string{"Unreadable", "", ""}}
	}
	return item{c.UUID, []string{
		cert.Subject.String(),
		cert.NotAfter.In(time.Local).Format("2006-01-02"),
		fmt.Sprintf("%x", sha256.Sum256(cert.Raw)),
	}}
}

func parseCertificate(data []byte) (*x509.Certificate, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("not a certificate in PEM form")
	}
	if next, _ := pem.Decode(rest); next != nil {
		return nil, errors.New("the file holds more than one PEM block")
	}
	return x509.ParseCertificate(block.Bytes)
}

// readCertificate loads a PEM file holding one certificate, and nothing that
// would send a private key along.
func readCertificate(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, certificateLimit+1))
	if err != nil {
		return "", err
	}
	if len(data) > certificateLimit {
		return "", errors.New("the file is too large for a certificate")
	}
	cert, err := parseCertificate(data)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})), nil
}

// addCertificate adds the certificate and returns the call that removes it.
func addCertificate(person, text string) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		before, err := c.Certificates(ctx, person)
		if err != nil {
			return nil, err
		}
		if err := c.AddCertificate(ctx, person, text); err != nil {
			return nil, err
		}
		after, err := c.Certificates(ctx, person)
		if err != nil {
			return nil, errNoUndo
		}
		for _, n := range after {
			if !slices.ContainsFunc(before, func(o kanidm.ClientCertificate) bool { return o.UUID == n.UUID }) {
				return func(ctx context.Context, c *kanidm.Client) error {
					now, err := c.Certificates(ctx, person)
					there := slices.ContainsFunc(now, func(o kanidm.ClientCertificate) bool { return o.UUID == n.UUID })
					if err != nil || !there {
						return err
					}
					return c.RemoveCertificate(ctx, n.UUID)
				}, nil
			}
		}
		return nil, nil
	}
}

// removeCertificate removes the certificate and returns the call that adds it
// again.
func removeCertificate(person, uuid string) reversible {
	return func(ctx context.Context, c *kanidm.Client) (call, error) {
		all, err := c.Certificates(ctx, person)
		if err != nil {
			return nil, err
		}
		if err := c.RemoveCertificate(ctx, uuid); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all, func(o kanidm.ClientCertificate) bool { return o.UUID == uuid })
		if i < 0 {
			return nil, errNoUndo
		}
		return func(ctx context.Context, c *kanidm.Client) error {
			now, err := c.Certificates(ctx, person)
			there := slices.ContainsFunc(now, func(o kanidm.ClientCertificate) bool { return o.PEM == all[i].PEM })
			if err != nil || there {
				return err
			}
			return c.AddCertificate(ctx, person, all[i].PEM)
		}, nil
	}
}

// certificates lists the client certificates of the person that now returns.
func (r *Root) certificates(cluster string, now func() kanidm.Entry) *manager {
	id := now().Get("uuid")
	cols := []ui.Column{{Title: "Subject", Width: 220}, {Title: "Expires", Width: 100}, {Title: "SHA-256 fingerprint", Width: 440}}
	m := r.newManager(cluster, "Add Certificate", cols,
		func(ctx context.Context, c *kanidm.Client) ([]item, error) {
			all, err := c.Certificates(ctx, id)
			var out []item
			for _, cert := range all {
				out = append(out, certificateItem(cert))
			}
			return out, err
		},
		func() { r.certificateForm(cluster, id, now().Get("name")) },
		func(uuid string) {
			r.app.ConfirmDanger("Remove certificate", "Remove this certificate from "+now().Get("name")+" on "+cluster+"?", "Remove", func() {
				r.record(cluster, "Remove certificate from "+now().Get("name"), removeCertificate(id, uuid), nil)
			})
		})
	m.none = "None, or not visible to this account"
	return m
}

func (r *Root) certificateForm(cluster, person, name string) {
	file := text("Certificate file", "", "PEM file")
	file.browse = func() {
		r.app.OpenFile(ui.FileDialog{
			Title:   "Add certificate",
			Filters: []ui.FileFilter{{Name: "Certificates", Exts: []string{"pem", "crt", "cer"}}},
		}, func(path string, err error) {
			switch {
			case err != nil:
				r.app.Alert("Add certificate", err.Error())
			case path != "":
				file.set(path)
				r.app.Invalidate()
			}
		})
	}
	r.form("Add certificate", "Add", func() string {
		path := strings.TrimSpace(file.val())
		if path == "" {
			return "Choose a file."
		}
		cert, err := readCertificate(path)
		if err != nil {
			return err.Error()
		}
		r.record(cluster, "Add certificate to "+name, addCertificate(person, cert), nil)
		return ""
	}, file)
}
