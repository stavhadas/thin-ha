package service

import (
	"context"
	"errors"

	"github.com/stavhadas/thin-ha/internal/system"
)

var errNoTLS = &Error{Code: CodeNotFound, Detail: "HTTPS is off on this hub"}

// TLS describes the HTTPS certificate in use (FR-64).
func (s *Service) TLS(ctx context.Context) (system.TLSInfo, error) {
	if err := requireAdmin(ctx); err != nil {
		return system.TLSInfo{}, err
	}
	if s.certs == nil {
		return system.TLSInfo{}, errNoTLS
	}
	return s.certs.Info(), nil
}

// CACertificate returns the certificate of the hub's CA as PEM. Everyone
// may read it: it holds no secret, and a phone has to trust it first.
func (s *Service) CACertificate() ([]byte, error) {
	if s.certs == nil {
		return nil, errNoTLS
	}
	return s.certs.CA(), nil
}

// UploadTLS uses the given certificate and key (PEM) from now on.
func (s *Service) UploadTLS(ctx context.Context, cert, key []byte) (system.TLSInfo, error) {
	return s.changeTLS(ctx, "certificate uploaded", func() error { return s.certs.Upload(cert, key) })
}

// ResetTLS goes back to the hub's own certificate.
func (s *Service) ResetTLS(ctx context.Context) (system.TLSInfo, error) {
	return s.changeTLS(ctx, "uploaded certificate removed", s.resetCerts)
}

func (s *Service) resetCerts() error { return s.certs.Reset() }

func (s *Service) changeTLS(ctx context.Context, done string, change func() error) (system.TLSInfo, error) {
	if _, err := s.TLS(ctx); err != nil {
		return system.TLSInfo{}, err
	}
	var fe *system.FieldError
	switch err := change(); {
	case errors.As(err, &fe):
		return system.TLSInfo{}, invalid(fe.Path, fe.Code, "%s", fe.Message)
	case err != nil:
		return system.TLSInfo{}, &Error{Code: CodeInternal, Detail: "saving the certificate failed", Err: err}
	}
	s.log.Info("https certificate changed", "change", done, "user", PrincipalOf(ctx).UserID)
	return s.certs.Info(), nil
}
