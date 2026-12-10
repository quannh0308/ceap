package ask

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	ciptypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sestypes "github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

type fakeSES struct {
	sent     *sesv2.SendEmailInput
	err      error
	verified bool
	getErr   error
}

func (f *fakeSES) SendEmail(_ context.Context, in *sesv2.SendEmailInput, _ ...func(*sesv2.Options)) (*sesv2.SendEmailOutput, error) {
	f.sent = in
	return &sesv2.SendEmailOutput{MessageId: aws.String("ses-1")}, f.err
}

func (f *fakeSES) GetEmailIdentity(_ context.Context, _ *sesv2.GetEmailIdentityInput, _ ...func(*sesv2.Options)) (*sesv2.GetEmailIdentityOutput, error) {
	return &sesv2.GetEmailIdentityOutput{VerifiedForSendingStatus: f.verified}, f.getErr
}

type fakeSNS struct {
	published *sns.PublishInput
	err       error
}

func (f *fakeSNS) Publish(_ context.Context, in *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	f.published = in
	return &sns.PublishOutput{MessageId: aws.String("sns-1")}, f.err
}

func (f *fakeSNS) GetTopicAttributes(_ context.Context, _ *sns.GetTopicAttributesInput, _ ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	return &sns.GetTopicAttributesOutput{}, f.err
}

func statusError(code int) error {
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: code}}, Err: errBoom}}
}

func TestChannelsSendEmailAndSMS(t *testing.T) {
	ses, topic := &fakeSES{}, &fakeSNS{}
	c := &Channels{SES: ses, SNS: topic, ConfigSet: "ceap-dev-asks"}
	id, err := c.SendEmail(context.Background(), EmailMessage{From: "a@shop.example", To: "success@simulator.amazonses.com", Subject: "s", Body: "b"})
	if err != nil || id != "ses-1" || aws.ToString(ses.sent.ConfigurationSetName) != "ceap-dev-asks" || ses.sent.Destination.ToAddresses[0] != "success@simulator.amazonses.com" {
		t.Fatalf("id %s, err %v, input %+v", id, err, ses.sent)
	}
	if id, err := c.PublishSMS(context.Background(), "+15555550100", "hi"); err != nil || id != "sns-1" || aws.ToString(topic.published.PhoneNumber) != "+15555550100" {
		t.Fatalf("id %s, err %v", id, err)
	}
	ses.err, topic.err = statusError(503), &smithy.GenericAPIError{Code: "Throttling"}
	if _, err := c.SendEmail(context.Background(), EmailMessage{}); !errors.Is(err, ErrRetryable) {
		t.Fatalf("a 503 must be retryable: %v", err)
	}
	if _, err := c.PublishSMS(context.Background(), "+1", "x"); !errors.Is(err, ErrRetryable) {
		t.Fatalf("a throttle must be retryable: %v", err)
	}
	ses.err = statusError(400)
	if _, err := c.SendEmail(context.Background(), EmailMessage{}); err == nil || errors.Is(err, ErrRetryable) {
		t.Fatalf("a 400 must not be retryable: %v", err)
	}
}

func TestChannelsPostSignedWebhooks(t *testing.T) {
	var gotSig, gotTS, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotSig, gotTS, gotBody = r.Header.Get(HeaderSignature), r.Header.Get(HeaderTimestamp), string(body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	c := &Channels{HTTP: srv.Client(), Now: func() time.Time { return fixedNow }}
	status, err := c.PostWebhook(context.Background(), srv.URL, []byte("k"), []byte(`{"a":1}`))
	ts := fixedNow.Unix()
	if err != nil || status != http.StatusAccepted || gotTS != strconv.FormatInt(ts, 10) || gotSig != SignWebhook([]byte("k"), ts, []byte(`{"a":1}`)) || gotBody != `{"a":1}` {
		t.Fatalf("status %d, err %v, sig %s, ts %s, body %s", status, err, gotSig, gotTS, gotBody)
	}
	if _, err := c.PostWebhook(context.Background(), "http://127.0.0.1:1", nil, nil); !errors.Is(err, ErrRetryable) {
		t.Fatalf("a refused connection must be retryable: %v", err)
	}
	if _, err := c.PostWebhook(context.Background(), "::bad", nil, nil); err == nil {
		t.Fatal("a bad URL must fail")
	}
}

func TestSignWebhookMatchesAKnownValue(t *testing.T) {
	got := SignWebhook([]byte("secret"), 1765274400, []byte(`{"x":1}`))
	if got != "sha256=3faedf58f63babc4af9d0453a8d8971e4b164df15e00a42b189a054910e08e40" {
		t.Fatalf("signature %s", got)
	}
	if SignWebhook([]byte("secret"), 1, []byte("a")) == SignWebhook([]byte("secret"), 2, []byte("a")) {
		t.Fatal("the timestamp must be signed")
	}
}

func TestChannelChecks(t *testing.T) {
	ses := &fakeSES{verified: true}
	c := &Channels{SES: ses, SNS: &fakeSNS{}}
	if err := c.CheckEmailIdentity(context.Background(), "shop.example"); err != nil {
		t.Fatal(err)
	}
	ses.verified = false
	if err := c.CheckEmailIdentity(context.Background(), "shop.example"); err == nil || err.Error() != "shop.example is not verified for sending" {
		t.Fatalf("err = %v", err)
	}
	ses.getErr = &sestypes.NotFoundException{}
	if err := c.CheckEmailIdentity(context.Background(), "shop.example"); err == nil || err.Error() != "shop.example is not an SES identity" {
		t.Fatalf("err = %v", err)
	}
	ses.getErr = errBoom
	if err := c.CheckEmailIdentity(context.Background(), "shop.example"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if err := c.CheckTopic(context.Background(), "arn:t"); err != nil {
		t.Fatal(err)
	}
	if err := (&Channels{SNS: &fakeSNS{err: errBoom}}).CheckTopic(context.Background(), "arn:t"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

type fakeSecretsAPI struct {
	putErr, createErr, getErr error
	created                   *secretsmanager.CreateSecretInput
	value                     *secretsmanager.GetSecretValueOutput
}

func (f *fakeSecretsAPI) PutSecretValue(context.Context, *secretsmanager.PutSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.PutSecretValueOutput, error) {
	return &secretsmanager.PutSecretValueOutput{}, f.putErr
}

func (f *fakeSecretsAPI) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	f.created = in
	return &secretsmanager.CreateSecretOutput{}, f.createErr
}

func (f *fakeSecretsAPI) GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return f.value, f.getErr
}

func TestSecretStore(t *testing.T) {
	api := &fakeSecretsAPI{}
	s := &SecretStore{Client: api, KeyID: "key"}
	if err := s.PutSecret(context.Background(), "n", []byte("v")); err != nil || api.created != nil {
		t.Fatalf("err %v, created %+v", err, api.created)
	}
	api.putErr = &smtypes.ResourceNotFoundException{}
	if err := s.PutSecret(context.Background(), "n", []byte("v")); err != nil || aws.ToString(api.created.KmsKeyId) != "key" {
		t.Fatalf("err %v, created %+v", err, api.created)
	}
	api.createErr = errBoom
	if err := s.PutSecret(context.Background(), "n", []byte("v")); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	api.value = &secretsmanager.GetSecretValueOutput{SecretBinary: []byte("bin")}
	if v, err := s.GetSecret(context.Background(), "n"); err != nil || string(v) != "bin" {
		t.Fatalf("value %s, err %v", v, err)
	}
	api.value = &secretsmanager.GetSecretValueOutput{SecretString: aws.String("text")}
	if v, err := s.GetSecret(context.Background(), "n"); err != nil || string(v) != "text" {
		t.Fatalf("value %s, err %v", v, err)
	}
	api.getErr = errBoom
	if _, err := s.GetSecret(context.Background(), "n"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

type fakeCognito struct {
	out *cip.AdminGetUserOutput
	err error
}

func (f fakeCognito) AdminGetUser(context.Context, *cip.AdminGetUserInput, ...func(*cip.Options)) (*cip.AdminGetUserOutput, error) {
	return f.out, f.err
}

func TestUserPoolLooksUpTheSubject(t *testing.T) {
	withSub := &cip.AdminGetUserOutput{Username: aws.String("mia"), UserAttributes: []ciptypes.AttributeType{{Name: aws.String("email")}, {Name: aws.String("sub"), Value: aws.String("sub-1")}}}
	if id, err := (&UserPool{Client: fakeCognito{out: withSub}}).LookupUser(context.Background(), "mia"); err != nil || id != "sub-1" {
		t.Fatalf("id %s, err %v", id, err)
	}
	if id, _ := (&UserPool{Client: fakeCognito{out: &cip.AdminGetUserOutput{Username: aws.String("mia")}}}).LookupUser(context.Background(), "mia"); id != "mia" {
		t.Fatalf("id %s", id)
	}
	if _, err := (&UserPool{Client: fakeCognito{err: &ciptypes.UserNotFoundException{}}}).LookupUser(context.Background(), "x"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := (&UserPool{Client: fakeCognito{err: errBoom}}).LookupUser(context.Background(), "x"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}
