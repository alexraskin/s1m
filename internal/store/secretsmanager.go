package store

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

// ErrBinarySecret is returned for secrets stored as SecretBinary, which s1m does not display.
var ErrBinarySecret = errors.New("binary secret — not displayed")

type secretsManagerAPI interface {
	secretsmanager.ListSecretsAPIClient
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

// SecretsManager is a read-only view of AWS Secrets Manager. Listing returns
// metadata only; values are fetched one secret at a time on demand.
type SecretsManager struct {
	api secretsManagerAPI
}

var _ Store = (*SecretsManager)(nil)

func NewSecretsManager(cfg aws.Config) *SecretsManager {
	return &SecretsManager{api: secretsmanager.NewFromConfig(cfg)}
}

func (s *SecretsManager) Kind() Kind    { return KindSecretsManager }
func (s *SecretsManager) Label() string { return "Secrets Manager" }

func (s *SecretsManager) List(ctx context.Context, page func([]Item) error) error {
	p := secretsmanager.NewListSecretsPaginator(s.api, &secretsmanager.ListSecretsInput{
		MaxResults: aws.Int32(100),
	})

	for p.HasMorePages() {
		out, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		items := make([]Item, 0, len(out.SecretList))
		for _, e := range out.SecretList {
			items = append(items, Item{
				Kind:         KindSecretsManager,
				Name:         aws.ToString(e.Name),
				Type:         "Secret",
				Sensitive:    true,
				LastModified: e.LastChangedDate,
				ARN:          aws.ToString(e.ARN),
				Description:  aws.ToString(e.Description),
				Tags:         tagMap(e.Tags),
			})
		}
		if err := page(items); err != nil {
			return err
		}
	}
	return nil
}

func (s *SecretsManager) Value(ctx context.Context, it Item) (string, error) {
	if it.Value != nil {
		return *it.Value, nil
	}
	id := it.ARN
	if id == "" {
		id = it.Name
	}
	out, err := s.api.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(id)})
	if err != nil {
		return "", err
	}
	if out.SecretString == nil {
		return "", ErrBinarySecret
	}
	return *out.SecretString, nil
}

func tagMap(tags []types.Tag) map[string]string {
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}
