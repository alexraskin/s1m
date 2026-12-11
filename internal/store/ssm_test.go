package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type fakeSSM struct {
	pages  [][]types.ParameterMetadata
	calls  int
	values map[string]string
	got    []*ssm.GetParameterInput
	tags   map[string][]types.Tag
}

func (f *fakeSSM) DescribeParameters(_ context.Context, in *ssm.DescribeParametersInput, _ ...func(*ssm.Options)) (*ssm.DescribeParametersOutput, error) {
	if aws.ToInt32(in.MaxResults) != 50 {
		panic("expected the 50-item page size")
	}
	page := f.pages[f.calls]
	f.calls++
	out := &ssm.DescribeParametersOutput{Parameters: page}
	if f.calls < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func TestSSMList(t *testing.T) {
	f := &fakeSSM{pages: [][]types.ParameterMetadata{
		{{Name: aws.String("/b/key"), Type: types.ParameterTypeSecureString, Version: 3, Description: aws.String("db")}},
		{{Name: aws.String("/a/key"), Type: types.ParameterTypeString, Version: 1}},
	}}
	s := &SSM{api: f}

	items, pages, err := collect(s)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 || pages != 2 {
		t.Fatalf("api calls = %d, pages = %d, want 2", f.calls, pages)
	}
	if len(items) != 2 || items[0].Name != "/b/key" || items[1].Name != "/a/key" {
		t.Fatalf("items should arrive in API order: %+v", items)
	}
	if !items[0].Sensitive || items[1].Sensitive {
		t.Errorf("only SecureString should be sensitive: %+v", items)
	}
	if items[0].Version != "3" || items[0].Kind != KindSSM || items[0].Description != "db" {
		t.Errorf("bad mapping: %+v", items[0])
	}
	for _, it := range items {
		if it.Value != nil {
			t.Errorf("listing must not carry values: %+v", it)
		}
	}
	if len(f.got) != 0 {
		t.Errorf("List fetched values: %d calls", len(f.got))
	}
}

func collect(s Store) (items []Item, pages int, err error) {
	err = s.List(context.Background(), func(p []Item) error {
		pages++
		items = append(items, p...)
		return nil
	})
	return items, pages, err
}

func TestListStopsOnPageError(t *testing.T) {
	f := &fakeSSM{pages: [][]types.ParameterMetadata{
		{{Name: aws.String("/a")}},
		{{Name: aws.String("/b")}},
	}}
	stop := errors.New("stop")
	err := (&SSM{api: f}).List(context.Background(), func([]Item) error { return stop })
	if !errors.Is(err, stop) || f.calls != 1 {
		t.Fatalf("err=%v calls=%d, want stop after first page", err, f.calls)
	}
}

func (f *fakeSSM) GetParameter(_ context.Context, in *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	f.got = append(f.got, in)
	v := f.values[aws.ToString(in.Name)]
	return &ssm.GetParameterOutput{Parameter: &types.Parameter{Name: in.Name, Value: &v}}, nil
}

func TestSSMValue(t *testing.T) {
	f := &fakeSSM{values: map[string]string{"/db/pass": "hunter2"}}
	s := &SSM{api: f}
	ctx := context.Background()

	if v, err := s.Value(ctx, Item{Name: "/db/pass"}); err != nil || v != "hunter2" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if len(f.got) != 1 || !aws.ToBool(f.got[0].WithDecryption) {
		t.Fatalf("expected one decrypted GetParameter, got %+v", f.got)
	}
	cached := "c"
	if v, _ := s.Value(ctx, Item{Name: "/x", Value: &cached}); v != "c" || len(f.got) != 1 {
		t.Fatalf("loaded value should not refetch: v=%q calls=%d", v, len(f.got))
	}
}

func (f *fakeSSM) ListTagsForResource(_ context.Context, in *ssm.ListTagsForResourceInput, _ ...func(*ssm.Options)) (*ssm.ListTagsForResourceOutput, error) {
	if in.ResourceType != types.ResourceTypeForTaggingParameter {
		panic("expected parameter resource type")
	}
	return &ssm.ListTagsForResourceOutput{TagList: f.tags[aws.ToString(in.ResourceId)]}, nil
}

func TestSSMTags(t *testing.T) {
	f := &fakeSSM{tags: map[string][]types.Tag{
		"/db/pass": {{Key: aws.String("env"), Value: aws.String("prod")}},
	}}
	s := &SSM{api: f}
	ctx := context.Background()

	tags, err := s.Tags(ctx, Item{Name: "/db/pass"})
	if err != nil || len(tags) != 1 || tags["env"] != "prod" {
		t.Fatalf("tags=%v err=%v", tags, err)
	}
	if tags, _ := s.Tags(ctx, Item{Name: "/untagged"}); tags == nil || len(tags) != 0 {
		t.Fatalf("untagged should be an empty, non-nil map: %#v", tags)
	}
}
