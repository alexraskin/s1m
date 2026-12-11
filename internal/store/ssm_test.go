package store

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type fakeSSM struct {
	pages [][]types.Parameter
	calls int
}

func (f *fakeSSM) GetParametersByPath(_ context.Context, in *ssm.GetParametersByPathInput, _ ...func(*ssm.Options)) (*ssm.GetParametersByPathOutput, error) {
	if !aws.ToBool(in.WithDecryption) || !aws.ToBool(in.Recursive) {
		panic("expected recursive, decrypted listing")
	}
	page := f.pages[f.calls]
	f.calls++
	out := &ssm.GetParametersByPathOutput{Parameters: page}
	if f.calls < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func TestSSMList(t *testing.T) {
	f := &fakeSSM{pages: [][]types.Parameter{
		{{Name: aws.String("/b/key"), Value: aws.String("secret"), Type: types.ParameterTypeSecureString, Version: 3}},
		{{Name: aws.String("/a/key"), Value: aws.String("plain"), Type: types.ParameterTypeString, Version: 1}},
	}}
	s := &SSM{api: f}

	items, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 {
		t.Fatalf("pages fetched = %d, want 2", f.calls)
	}
	if len(items) != 2 || items[0].Name != "/a/key" || items[1].Name != "/b/key" {
		t.Fatalf("items not sorted by name: %+v", items)
	}
	if items[0].Sensitive || !items[1].Sensitive {
		t.Errorf("only SecureString should be sensitive: %+v", items)
	}
	if items[1].Version != "3" || items[1].Kind != KindSSM || *items[1].Value != "secret" {
		t.Errorf("bad mapping: %+v", items[1])
	}
}
