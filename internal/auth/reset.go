package auth

import (
	"context"
	"crypto/rand"
	"strings"
)

// ResetPassword gives a user a new random password, ends their sessions and
// returns the password (decision 0016). It works on the database alone, so
// `thin-ha reset-password` can call it while the hub runs: the hub notices
// at the next login, or within the hour. Errors: ErrNotFound.
func ResetPassword(ctx context.Context, st Store, username string) (string, error) {
	rows, err := st.Users(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Username == strings.ToLower(username) {
			password := strings.ToLower(rand.Text()[:16]) // 80 random bits
			return password, st.SetPassword(ctx, r.ID, HashPassword(password, DefaultParams), "")
		}
	}
	return "", ErrNotFound
}
