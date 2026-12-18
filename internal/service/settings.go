package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/stavhadas/thin-ha/internal/system"
)

// Settings returns the current settings (FR-72).
func (s *Service) Settings(ctx context.Context) (system.Settings, error) {
	if s.settings == nil {
		return system.DefaultSettings(), nil
	}
	st, err := s.settings.Get(ctx)
	return st, s.wrapSettings(err)
}

// UpdateSettings applies a JSON merge patch to the settings. A non-empty
// ifMatch must be the current ETag.
func (s *Service) UpdateSettings(ctx context.Context, patch json.RawMessage, ifMatch string) (system.Settings, error) {
	if err := requireAdmin(ctx); err != nil {
		return system.Settings{}, err
	}
	if s.settings == nil {
		return system.Settings{}, errorf(CodeInternal, "settings are not available")
	}
	st, err := s.settings.Update(ctx, patch, ifMatch)
	return st, s.wrapSettings(err)
}

func (s *Service) wrapSettings(err error) error {
	var fe *system.FieldError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, system.ErrConflict):
		return errorf(CodeConflict, "the settings changed; read them again")
	case errors.As(err, &fe):
		return &Error{Code: CodeValidation, Detail: fe.Message, Fields: []FieldError{{Path: fe.Path, Code: fe.Code, Message: fe.Message}}}
	}
	return &Error{Code: CodeInternal, Detail: "reading or saving the settings failed", Err: err}
}
