package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

type fakeSM struct {
	pages   [][]types.SecretListEntry
	calls   int
	values  map[string]*secretsmanager.GetSecretValueOutput
	fetched []string
}

func (f *fakeSM) ListSecrets(_ context.Context, _ *secretsmanager.ListSecretsInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	page := f.pages[f.calls]
	f.calls++
	out := &secretsmanager.ListSecretsOutput{SecretList: page}
	if f.calls < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func (f *fakeSM) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	id := aws.ToString(in.SecretId)
	f.fetched = append(f.fetched, id)
	return f.values[id], nil
}

func TestSecretsManagerList(t *testing.T) {
	f := &fakeSM{pages: [][]types.SecretListEntry{
		{{Name: aws.String("prod/db"), ARN: aws.String("arn:db"), Description: aws.String("database"),
			Tags: []types.Tag{{Key: aws.String("team"), Value: aws.String("core")}}}},
		{{Name: aws.String("dev/db"), ARN: aws.String("arn:dev")}},
	}}
	s := &SecretsManager{api: f}

	items, pages, err := collect(s)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 || pages != 2 || len(items) != 2 {
		t.Fatalf("calls=%d pages=%d items=%+v", f.calls, pages, items)
	}
	if items[0].Description != "database" || items[1].Name != "dev/db" {
		t.Fatalf("bad items: %+v", items)
	}
	if items[0].Tags["team"] != "core" || items[1].Tags == nil || len(items[1].Tags) != 0 {
		t.Fatalf("tags should come from the listing, empty when untagged: %#v %#v", items[0].Tags, items[1].Tags)
	}
	for _, it := range items {
		if it.Value != nil || !it.Sensitive || it.Kind != KindSecretsManager {
			t.Errorf("listing must not carry values and must be sensitive: %+v", it)
		}
	}
	if len(f.fetched) != 0 {
		t.Errorf("List fetched values: %v", f.fetched)
	}
}

func TestSecretsManagerValue(t *testing.T) {
	f := &fakeSM{values: map[string]*secretsmanager.GetSecretValueOutput{
		"arn:db":  {SecretString: aws.String(`{"a":1}`)},
		"bin":     {SecretBinary: []byte{1, 2}},
		"by-name": {SecretString: aws.String("x")},
	}}
	s := &SecretsManager{api: f}
	ctx := context.Background()

	if v, err := s.Value(ctx, Item{Name: "prod/db", ARN: "arn:db"}); err != nil || v != `{"a":1}` {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if v, err := s.Value(ctx, Item{Name: "by-name"}); err != nil || v != "x" {
		t.Fatalf("fallback to name: v=%q err=%v", v, err)
	}
	if _, err := s.Value(ctx, Item{Name: "b", ARN: "bin"}); !errors.Is(err, ErrBinarySecret) {
		t.Fatalf("binary: err=%v", err)
	}
	cached := "c"
	if v, _ := s.Value(ctx, Item{Name: "z", Value: &cached}); v != "c" || len(f.fetched) != 3 {
		t.Fatalf("loaded value should not refetch: v=%q fetched=%v", v, f.fetched)
	}
}
