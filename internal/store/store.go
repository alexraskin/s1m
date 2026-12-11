// Package store abstracts the AWS backends s1m can browse.
package store

import (
	"context"
	"time"
)

type Kind string

const (
	KindSSM            Kind = "ssm"
	KindSecretsManager Kind = "secretsmanager"
)

type Item struct {
	Kind Kind
	Name string
	// Value is nil until fetched; backends with expensive reads load it lazily.
	Value        *string
	Type         string
	Sensitive    bool
	Version      string
	LastModified *time.Time
	ARN          string
	Description  string
	// Tags is nil until loaded; an empty map means the item has no tags.
	Tags map[string]string
}

// Store is a read-only view over a backend.
type Store interface {
	Kind() Kind
	Label() string
	// List calls page for each batch of items as the backend returns them, in
	// no particular order. Listing stops at the first error page returns.
	List(ctx context.Context, page func([]Item) error) error
	// Value returns the item's value, fetching it if the item does not carry one.
	Value(ctx context.Context, it Item) (string, error)
}

// Tagger is implemented by backends whose listing does not include tags.
type Tagger interface {
	Tags(ctx context.Context, it Item) (map[string]string, error)
}
