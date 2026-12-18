package system

import (
	"context"
	"encoding/json"
)

// onboardingKey is where the onboarding progress is stored.
const onboardingKey = "onboarding"

// Onboarding is which first-run steps are done (FR-70).
type Onboarding struct {
	LocationSet bool `json:"location_set"`
	Completed   bool `json:"completed"`
}

// Onboarding returns the progress. A hub whose location was set before
// onboarding existed has that step done.
func (m *Manager) Onboarding(ctx context.Context) (Onboarding, error) {
	var o Onboarding
	raw, ok, err := m.store.Setting(ctx, onboardingKey)
	if err != nil {
		return o, err
	}
	if ok {
		_ = json.Unmarshal(raw, &o) // unreadable: start over, the steps are safe to repeat
	}
	if !o.LocationSet {
		if _, o.LocationSet, err = m.store.Setting(ctx, settingsPrefix+"location"); err != nil {
			return o, err
		}
	}
	return o, nil
}

// SetOnboarding saves the progress.
func (m *Manager) SetOnboarding(ctx context.Context, o Onboarding) error {
	raw, _ := json.Marshal(o) // a struct of bools always marshals
	return m.store.PutSetting(ctx, onboardingKey, raw)
}
