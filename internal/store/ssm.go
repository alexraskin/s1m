package store

import (
	"context"
	"errors"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type ssmAPI interface {
	ssm.DescribeParametersAPIClient
	GetParameter(ctx context.Context, in *ssm.GetParameterInput, opts ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
	ListTagsForResource(ctx context.Context, in *ssm.ListTagsForResourceInput, opts ...func(*ssm.Options)) (*ssm.ListTagsForResourceOutput, error)
}

// SSM is a read-only view of Systems Manager Parameter Store. Listing returns metadata only, 50 per
// call and without decrypting; values are fetched one parameter at a time on demand.
type SSM struct {
	api ssmAPI
}

var (
	_ Store  = (*SSM)(nil)
	_ Tagger = (*SSM)(nil)
)

func NewSSM(cfg aws.Config) *SSM {
	return &SSM{api: ssm.NewFromConfig(cfg)}
}

func (s *SSM) Kind() Kind    { return KindSSM }
func (s *SSM) Label() string { return "SSM" }

func (s *SSM) List(ctx context.Context, page func([]Item) error) error {
	p := ssm.NewDescribeParametersPaginator(s.api, &ssm.DescribeParametersInput{
		MaxResults: aws.Int32(50),
	})

	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		items := make([]Item, 0, len(out.Parameters))
		for _, prm := range out.Parameters {
			items = append(items, Item{
				Kind:         KindSSM,
				Name:         aws.ToString(prm.Name),
				Type:         string(prm.Type),
				Sensitive:    prm.Type == types.ParameterTypeSecureString,
				Version:      strconv.FormatInt(prm.Version, 10),
				LastModified: prm.LastModifiedDate,
				ARN:          aws.ToString(prm.ARN),
				Description:  aws.ToString(prm.Description),
			})
		}
		if err := page(items); err != nil {
			return err
		}
	}
	return nil
}

func (s *SSM) Value(ctx context.Context, it Item) (string, error) {
	if it.Value != nil {
		return *it.Value, nil
	}
	out, err := s.api.GetParameter(ctx, &ssm.GetParameterInput{
		Name:           aws.String(it.Name),
		WithDecryption: aws.Bool(true),
	})
	if err != nil {
		return "", err
	}
	if out.Parameter == nil {
		return "", errors.New("parameter missing from response")
	}
	return aws.ToString(out.Parameter.Value), nil
}

// Tags makes one call per parameter; DescribeParameters does not return them.
func (s *SSM) Tags(ctx context.Context, it Item) (map[string]string, error) {
	out, err := s.api.ListTagsForResource(ctx, &ssm.ListTagsForResourceInput{
		ResourceType: types.ResourceTypeForTaggingParameter,
		ResourceId:   aws.String(it.Name),
	})
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(out.TagList))
	for _, t := range out.TagList {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m, nil
}
