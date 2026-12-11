package store

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type ssmAPI interface {
	ssm.GetParametersByPathAPIClient
	PutParameter(ctx context.Context, in *ssm.PutParameterInput, opts ...func(*ssm.Options)) (*ssm.PutParameterOutput, error)
	DeleteParameter(ctx context.Context, in *ssm.DeleteParameterInput, opts ...func(*ssm.Options)) (*ssm.DeleteParameterOutput, error)
}

// SSM is Systems Manager Parameter Store. Values are decrypted at list time.
type SSM struct {
	api ssmAPI
}

var (
	_ Store  = (*SSM)(nil)
	_ Writer = (*SSM)(nil)
)

func NewSSM(cfg aws.Config) *SSM {
	return &SSM{api: ssm.NewFromConfig(cfg)}
}

func (s *SSM) Kind() Kind    { return KindSSM }
func (s *SSM) Label() string { return "SSM" }

func (s *SSM) Types() []string {
	return []string{
		string(types.ParameterTypeString),
		string(types.ParameterTypeSecureString),
		string(types.ParameterTypeStringList),
	}
}

func (s *SSM) List(ctx context.Context) ([]Item, error) {
	p := ssm.NewGetParametersByPathPaginator(s.api, &ssm.GetParametersByPathInput{
		Path:           aws.String("/"),
		Recursive:      aws.Bool(true),
		WithDecryption: aws.Bool(true),
	})

	var items []Item
	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, prm := range out.Parameters {
			items = append(items, Item{
				Kind:         KindSSM,
				Name:         aws.ToString(prm.Name),
				Value:        prm.Value,
				Type:         string(prm.Type),
				Sensitive:    prm.Type == types.ParameterTypeSecureString,
				Version:      strconv.FormatInt(prm.Version, 10),
				LastModified: prm.LastModifiedDate,
				ARN:          aws.ToString(prm.ARN),
			})
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func (s *SSM) Value(_ context.Context, it Item) (string, error) {
	if it.Value == nil {
		return "", errors.New("parameter value not loaded")
	}
	return *it.Value, nil
}

func (s *SSM) Put(ctx context.Context, it Item) error {
	if it.Value == nil {
		return errors.New("parameter value is empty")
	}
	_, err := s.api.PutParameter(ctx, &ssm.PutParameterInput{
		Name:      aws.String(it.Name),
		Type:      types.ParameterType(it.Type),
		Value:     it.Value,
		Overwrite: aws.Bool(true),
	})
	return err
}

func (s *SSM) Delete(ctx context.Context, name string) error {
	_, err := s.api.DeleteParameter(ctx, &ssm.DeleteParameterInput{Name: aws.String(name)})
	return err
}
