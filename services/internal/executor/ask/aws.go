package ask

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	ciptypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sestypes "github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
)

const (
	HeaderSignature = "X-Ceap-Signature"
	HeaderTimestamp = "X-Ceap-Timestamp"
)

type SESAPI interface {
	SendEmail(ctx context.Context, in *sesv2.SendEmailInput, opts ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error)
	GetEmailIdentity(ctx context.Context, in *sesv2.GetEmailIdentityInput, opts ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error)
}

type SNSAPI interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
	GetTopicAttributes(ctx context.Context, in *sns.GetTopicAttributesInput, opts ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error)
}

type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Channels sends asks through SES, SNS and signed webhooks and runs the channel test calls.
type Channels struct {
	SES       SESAPI
	SNS       SNSAPI
	HTTP      HTTPDoer
	ConfigSet string
	Now       func() time.Time
}

func (c *Channels) SendEmail(ctx context.Context, m EmailMessage) (string, error) {
	out, err := c.SES.SendEmail(ctx, &sesv2.SendEmailInput{
		FromEmailAddress:     aws.String(m.From),
		Destination:          &sestypes.Destination{ToAddresses: []string{m.To}},
		ConfigurationSetName: aws.String(c.ConfigSet),
		Content: &sestypes.EmailContent{Simple: &sestypes.Message{
			Subject: &sestypes.Content{Data: aws.String(m.Subject)},
			Body:    &sestypes.Body{Text: &sestypes.Content{Data: aws.String(m.Body)}},
		}},
	})
	if err != nil {
		return "", fmt.Errorf("send email: %w", classifyAWSError(err))
	}
	return aws.ToString(out.MessageId), nil
}

func (c *Channels) PublishSMS(ctx context.Context, phone, text string) (string, error) {
	out, err := c.SNS.Publish(ctx, &sns.PublishInput{PhoneNumber: aws.String(phone), Message: aws.String(text)})
	if err != nil {
		return "", fmt.Errorf("publish sms: %w", classifyAWSError(err))
	}
	return aws.ToString(out.MessageId), nil
}

func (c *Channels) PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("build webhook request: %w", err)
	}
	ts := c.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(HeaderSignature, SignWebhook(secret, ts, body))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("post webhook: %w: %w", ErrRetryable, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func (c *Channels) CheckEmailIdentity(ctx context.Context, identity string) error {
	out, err := c.SES.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(identity)})
	var missing *sestypes.NotFoundException
	if errors.As(err, &missing) {
		return fmt.Errorf("%s is not an SES identity", identity)
	}
	if err != nil {
		return fmt.Errorf("read SES identity %s: %w", identity, err)
	}
	if !out.VerifiedForSendingStatus {
		return fmt.Errorf("%s is not verified for sending", identity)
	}
	return nil
}

func (c *Channels) CheckTopic(ctx context.Context, arn string) error {
	if _, err := c.SNS.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: aws.String(arn)}); err != nil {
		return fmt.Errorf("read SNS topic %s: %w", arn, err)
	}
	return nil
}

type SecretsAPI interface {
	PutSecretValue(ctx context.Context, in *secretsmanager.PutSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error)
	CreateSecret(ctx context.Context, in *secretsmanager.CreateSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error)
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

type SecretStore struct {
	Client SecretsAPI
	KeyID  string
}

func (s *SecretStore) PutSecret(ctx context.Context, name string, value []byte) error {
	_, err := s.Client.PutSecretValue(ctx, &secretsmanager.PutSecretValueInput{SecretId: aws.String(name), SecretBinary: value})
	var missing *smtypes.ResourceNotFoundException
	if errors.As(err, &missing) {
		_, err = s.Client.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: aws.String(name), SecretBinary: value, KmsKeyId: aws.String(s.KeyID)})
	}
	if err != nil {
		return fmt.Errorf("store secret %s: %w", name, err)
	}
	return nil
}

func (s *SecretStore) GetSecret(ctx context.Context, name string) ([]byte, error) {
	out, err := s.Client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(name)})
	if err != nil {
		return nil, fmt.Errorf("read secret %s: %w", name, err)
	}
	if out.SecretBinary != nil {
		return out.SecretBinary, nil
	}
	return []byte(aws.ToString(out.SecretString)), nil
}

type CognitoAPI interface {
	AdminGetUser(ctx context.Context, in *cip.AdminGetUserInput, opts ...func(*cip.Options)) (*cip.AdminGetUserOutput, error)
}

type UserPool struct {
	Client CognitoAPI
	PoolID string
}

// LookupEmail reads a person's email by their user id, which is their user name in a pool that signs in by email.
func (p *UserPool) LookupEmail(ctx context.Context, sub string) (string, error) {
	out, err := p.Client.AdminGetUser(ctx, &cip.AdminGetUserInput{UserPoolId: aws.String(p.PoolID), Username: aws.String(sub)})
	if err != nil {
		return "", fmt.Errorf("look up user %q: %w", sub, err)
	}
	for _, a := range out.UserAttributes {
		if aws.ToString(a.Name) == "email" {
			return aws.ToString(a.Value), nil
		}
	}
	return "", nil
}

func (p *UserPool) LookupUser(ctx context.Context, username string) (string, error) {
	out, err := p.Client.AdminGetUser(ctx, &cip.AdminGetUserInput{UserPoolId: aws.String(p.PoolID), Username: aws.String(username)})
	var missing *ciptypes.UserNotFoundException
	if errors.As(err, &missing) {
		return "", fmt.Errorf("user %q: %w", username, ErrUserNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("look up user %q: %w", username, err)
	}
	for _, a := range out.UserAttributes {
		if aws.ToString(a.Name) == "sub" {
			return aws.ToString(a.Value), nil
		}
	}
	return aws.ToString(out.Username), nil
}
