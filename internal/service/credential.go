package service

import (
	"context"
	"encoding/json"
	"errors"
	"unicode"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/store"
)

// maxCredential bounds a credential's length; Sensibo's API keys are 30
// characters.
const maxCredential = 512

// credentialKey is the settings key of an adapter's credential (decision
// 0014). Like the Zigbee network key it lives in the DB and in backups.
func credentialKey(name string) string { return "adapter." + name + ".credential" }

// LoadCredential returns an adapter's stored credential, "" if none. The
// wiring reads it before the adapter starts.
func LoadCredential(ctx context.Context, db *store.DB, name string) (string, error) {
	raw, ok, err := db.Setting(ctx, credentialKey(name))
	if err != nil || !ok {
		return "", err
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", nil // not a string: treated as unset
	}
	return s, nil
}

func (s *Service) credentialed(name string) (adapter.Credentialed, *Error) {
	ad := s.adapterNamed(name)
	if ad == nil {
		return nil, errorf(CodeNotFound, "no such adapter")
	}
	c, ok := ad.(adapter.Credentialed)
	if !ok {
		return nil, errorf(CodeNotSupported, "the %s adapter takes no credential", adapterLabel(name))
	}
	if s.db == nil {
		return nil, errorf(CodeInternal, "no database")
	}
	return c, nil
}

// SetAdapterCredential checks a credential with the adapter's service and
// stores it. The credential is never logged or returned.
func (s *Service) SetAdapterCredential(ctx context.Context, name, secret string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	c, e := s.credentialed(name)
	if e != nil {
		return e
	}
	if secret == "" || len(secret) > maxCredential || !printable(secret) {
		return invalid("/secret", "pattern", "the credential must be 1 to %d printable characters", maxCredential)
	}
	if err := c.SetCredential(ctx, secret); err != nil {
		switch {
		case errors.Is(err, adapter.ErrBadCredential):
			return &Error{Code: CodeValidation, Detail: adapterLabel(name) + " refused this credential",
				Fields: []FieldError{{Path: "/secret", Code: "refused", Message: "refused by " + adapterLabel(name)}}}
		case errors.Is(err, adapter.ErrUnavailable):
			return &Error{Code: CodeAdapterUnavailable, Detail: "can't reach " + adapterLabel(name) + " to check the credential", Err: err}
		}
		return &Error{Code: CodeInternal, Detail: "credential check failed", Err: err}
	}
	b, _ := json.Marshal(secret) // a string always marshals
	if err := s.db.PutSetting(ctx, credentialKey(name), b); err != nil {
		return &Error{Code: CodeInternal, Detail: "saving the credential failed", Err: err}
	}
	s.log.Info("adapter credential set", "adapter", name)
	return nil
}

// RemoveAdapterCredential forgets an adapter's credential; its devices go
// unavailable until a new one is set.
func (s *Service) RemoveAdapterCredential(ctx context.Context, name string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	c, e := s.credentialed(name)
	if e != nil {
		return e
	}
	if err := s.db.PutSetting(ctx, credentialKey(name), json.RawMessage(`""`)); err != nil {
		return &Error{Code: CodeInternal, Detail: "removing the credential failed", Err: err}
	}
	if err := c.SetCredential(ctx, ""); err != nil {
		return &Error{Code: CodeInternal, Detail: "removing the credential failed", Err: err}
	}
	s.log.Info("adapter credential removed", "adapter", name)
	return nil
}

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// adapterLabel is an adapter's name for people.
func adapterLabel(name string) string {
	if l := map[string]string{"zigbee": "Zigbee", "yeelight": "Yeelight", "sensibo": "Sensibo"}[name]; l != "" {
		return l
	}
	return name
}
