package service

import "context"

// EventCommand is published on the bus (not to clients) after a command was
// sent, for the logbook (FR-52). Data: command, params, source.
const EventCommand = "command"

// Source is who sent a command: kind "user" (the API or UI) or
// "automation" with the automation's name in ID. A user's ID is their user
// ID.
type Source struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
}

type sourceKey struct{}

// WithSource returns ctx carrying the source of the commands sent with it.
func WithSource(ctx context.Context, src Source) context.Context {
	return context.WithValue(ctx, sourceKey{}, src)
}

// SourceOf returns the source in ctx; without one it is a user.
func SourceOf(ctx context.Context) Source {
	if src, ok := ctx.Value(sourceKey{}).(Source); ok {
		return src
	}
	return Source{Kind: "user"}
}
