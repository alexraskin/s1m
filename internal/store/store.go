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
}

// Store is a read-only view over a backend.
type Store interface {
	Kind() Kind
	Label() string
	List(ctx context.Context) ([]Item, error)
	// Value returns the item's value, fetching it if the item does not carry one.
	Value(ctx context.Context, it Item) (string, error)
}

// Writer is implemented by backends that support create, update and delete.
type Writer interface {
	Put(ctx context.Context, it Item) error
	Delete(ctx context.Context, name string) error
	Types() []string
}
