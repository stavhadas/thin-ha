package service

import (
	"context"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// EventNotification is published when a notification is added or changed;
// its Data is the Notification (ws-protocol §4).
const EventNotification = "notification"

// KeepNotifications is how many notifications the inbox keeps (arch §6.3).
const KeepNotifications = 500

// Notification is one inbox entry (api/openapi.yaml Notification).
type Notification struct {
	ID      string
	At      time.Time
	Title   string
	Message string
	Read    bool
	Source  Source
}

// NotificationPage is one page of the inbox, newest first.
type NotificationPage struct {
	Items      []Notification
	Unread     int
	NextCursor string // "" on the last page
}

func fromNotificationRow(n store.NotificationRow) Notification {
	return Notification{ID: n.ID, At: n.At, Title: n.Title, Message: n.Message, Read: n.Read,
		Source: Source{Kind: n.SourceKind, ID: n.SourceID}}
}

// Notify adds a notification to the inbox (FR-26). The source is the
// context's (WithSource). A title longer than 100 characters, or a message
// longer than 1000, is cut.
func (s *Service) Notify(ctx context.Context, title, message string) (Notification, error) {
	if s.db == nil {
		return Notification{}, errorf(CodeInternal, "notifications are not available")
	}
	now := s.clk.Now()
	src := SourceOf(ctx)
	n := Notification{ID: ids.New("ntf_", now), At: now, Title: cut(strings.TrimSpace(title), 100),
		Message: cut(message, 1000), Source: src}
	if err := s.db.InsertNotification(ctx, store.NotificationRow{ID: n.ID, At: n.At, Title: n.Title, Message: n.Message,
		SourceKind: src.Kind, SourceID: src.ID}); err != nil {
		return Notification{}, &Error{Code: CodeInternal, Detail: "saving the notification failed", Err: err}
	}
	if err := s.db.PurgeNotifications(ctx, KeepNotifications); err != nil {
		s.log.Warn("notifications not purged", "err", err)
	}
	s.states.Publish(state.Event{Type: EventNotification, Data: n})
	return n, nil
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Notifications returns a page of the inbox. cursor is the last ID of the
// previous page.
func (s *Service) Notifications(ctx context.Context, unreadOnly bool, limit int, cursor string) (NotificationPage, error) {
	if s.db == nil {
		return NotificationPage{}, errorf(CodeInternal, "notifications are not available")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, unread, err := s.db.Notifications(ctx, store.NotificationQuery{UnreadOnly: unreadOnly, Before: cursor, Limit: limit + 1})
	if err != nil {
		return NotificationPage{}, &Error{Code: CodeInternal, Detail: "reading notifications failed", Err: err}
	}
	page := NotificationPage{Unread: unread, Items: []Notification{}}
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = rows[limit-1].ID
	}
	for _, r := range rows {
		page.Items = append(page.Items, fromNotificationRow(r))
	}
	return page, nil
}

// SetNotificationRead marks one notification read or unread.
func (s *Service) SetNotificationRead(ctx context.Context, id string, read bool) (Notification, error) {
	if s.db == nil {
		return Notification{}, errorf(CodeInternal, "notifications are not available")
	}
	row, ok, err := s.db.Notification(ctx, id)
	switch {
	case err != nil:
		return Notification{}, &Error{Code: CodeInternal, Detail: "reading the notification failed", Err: err}
	case !ok:
		return Notification{}, errorf(CodeNotFound, "no such notification")
	}
	if row.Read != read {
		if err := s.db.SetNotificationRead(ctx, id, read); err != nil {
			return Notification{}, &Error{Code: CodeInternal, Detail: "saving the notification failed", Err: err}
		}
		row.Read = read
	}
	n := fromNotificationRow(row)
	s.states.Publish(state.Event{Type: EventNotification, Data: n})
	return n, nil
}

// MarkAllNotificationsRead marks the whole inbox read.
func (s *Service) MarkAllNotificationsRead(ctx context.Context) error {
	if s.db == nil {
		return errorf(CodeInternal, "notifications are not available")
	}
	if err := s.db.MarkAllNotificationsRead(ctx); err != nil {
		return &Error{Code: CodeInternal, Detail: "saving the notifications failed", Err: err}
	}
	return nil
}

// DeleteNotification deletes one notification.
func (s *Service) DeleteNotification(ctx context.Context, id string) error {
	if s.db == nil {
		return errorf(CodeInternal, "notifications are not available")
	}
	_, ok, err := s.db.Notification(ctx, id)
	switch {
	case err != nil:
		return &Error{Code: CodeInternal, Detail: "reading the notification failed", Err: err}
	case !ok:
		return errorf(CodeNotFound, "no such notification")
	}
	if err := s.db.DeleteNotification(ctx, id); err != nil {
		return &Error{Code: CodeInternal, Detail: "deleting the notification failed", Err: err}
	}
	return nil
}
