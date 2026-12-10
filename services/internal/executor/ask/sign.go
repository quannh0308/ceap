package ask

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/smithy-go"
)

var ErrRetryable = errors.New("retryable send failure")

type EmailMessage struct {
	From, To, Subject, Body string
}

type Sender interface {
	SendEmail(ctx context.Context, m EmailMessage) (string, error)
	PublishSMS(ctx context.Context, phone, text string) (string, error)
	PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error)
}

func SignWebhook(secret []byte, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func IsRetryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

func classifyAWSError(err error) error {
	var resp *awshttp.ResponseError
	if errors.As(err, &resp) && IsRetryableStatus(resp.HTTPStatusCode()) {
		return fmt.Errorf("%w: %w", ErrRetryable, err)
	}
	var api smithy.APIError
	if errors.As(err, &api) && (strings.Contains(api.ErrorCode(), "Throttl") || api.ErrorCode() == "TooManyRequestsException") {
		return fmt.Errorf("%w: %w", ErrRetryable, err)
	}
	return err
}
