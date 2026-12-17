package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"
)

const (
	SignatureHeader = "X-Ceap-Signature"
	KeyHeader       = "Idempotency-Key"
	signaturePrefix = "sha256="
	CallTimeout     = 30 * time.Second
	MaxRetries      = 3
	MaxReplyBytes   = 64 << 10
	StatusSent      = "sent"
	StatusFilled    = "filled"
	StatusFailed    = "failed"
	StatusBusy      = "in_progress"
	StatusHandoff   = "handoff"
	TargetLambda    = "lambda"
	TargetHTTPS     = "https"
	channelPrefix   = "app:"
)

var (
	ErrTransient    = errors.New("the app call failed for a reason that a retry can fix")
	ErrBadReply     = errors.New("the app reply does not match the channel contract")
	ErrGaveUp       = errors.New("the app did not answer after all retries")
	refPattern      = regexp.MustCompile(`^app:([a-z][a-z0-9-]{2,39})/([a-z][a-z0-9-]{2,39})$`)
	replyStatuses   = []string{StatusSent, StatusFilled, StatusFailed, StatusBusy, StatusHandoff}
	backoffSchedule = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}
)

type ChannelRequest struct {
	Contract       int               `json:"contract"`
	ActionID       string            `json:"actionId"`
	IdempotencyKey string            `json:"idempotencyKey,omitempty"`
	Kind           string            `json:"kind"`
	Gap            map[string]any    `json:"gap"`
	Config         map[string]string `json:"config"`
}

type ChannelReply struct {
	Contract int             `json:"contract,omitempty"`
	Status   string          `json:"status"`
	Result   json.RawMessage `json:"result"`
}

type Target struct {
	Runtime string
	Name    string
}

type SignedCall struct {
	Body      []byte
	Signature string
	Key       string
}

type Invoker interface {
	InvokeApp(ctx context.Context, target Target, call SignedCall) ([]byte, error)
}

type Dispatcher struct {
	Invoker Invoker
	Target  Target
	Key     []byte
	Timeout time.Duration
	Sleep   func(ctx context.Context, d time.Duration) error
}

func SignBody(key, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return signaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

func VerifySignature(key, body []byte, signature string) bool {
	return hmac.Equal([]byte(SignBody(key, body)), []byte(signature))
}

func IdempotencyKey(actionID string, group int) string {
	return fmt.Sprintf("ceap:%s:%d", actionID, max(group, 1))
}

func ParseChannelRef(ref string) (appID, name string, ok bool) {
	m := refPattern.FindStringSubmatch(ref)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func IsChannelRef(ref string) bool {
	return len(ref) > len(channelPrefix) && ref[:len(channelPrefix)] == channelPrefix
}

func AcceptsContract(v int) bool {
	return v == 0 || v == Contract || v == Contract-1 && Contract > 1
}

func DispatchAction(ctx context.Context, d Dispatcher, req ChannelRequest) (ChannelReply, error) {
	req.Contract = Contract
	body, err := json.Marshal(req)
	if err != nil {
		return ChannelReply{}, fmt.Errorf("encode action %s: %w", req.ActionID, err)
	}
	call := SignedCall{Body: body, Signature: SignBody(d.Key, body), Key: req.IdempotencyKey}
	var last error
	for attempt := 0; attempt <= MaxRetries; attempt++ {
		if attempt > 0 {
			if err := d.Sleep(ctx, backoffSchedule[attempt-1]); err != nil {
				return ChannelReply{}, fmt.Errorf("wait to retry action %s: %w", req.ActionID, err)
			}
		}
		reply, err := checkReply(invokeOnce(ctx, d, call))
		if err == nil && reply.Status == StatusBusy {
			err = fmt.Errorf("action %s key %s: %w", req.ActionID, req.IdempotencyKey, ErrTransient)
		}
		if !errors.Is(err, ErrTransient) {
			return reply, wrapCall(err, req.ActionID)
		}
		last = err
	}
	return ChannelReply{}, fmt.Errorf("action %s: %w: %w", req.ActionID, ErrGaveUp, last)
}

func invokeOnce(ctx context.Context, d Dispatcher, call SignedCall) ([]byte, error) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = CallTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply, err := d.Invoker.InvokeApp(callCtx, d.Target, call)
	if err != nil && errors.Is(callCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, fmt.Errorf("%w: %w", ErrTransient, err)
	}
	return reply, err
}

func wrapCall(err error, actionID string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("call app for action %s: %w", actionID, err)
}

func checkReply(raw []byte, err error) (ChannelReply, error) {
	if err != nil {
		return ChannelReply{}, err
	}
	if len(raw) > MaxReplyBytes {
		return ChannelReply{}, fmt.Errorf("reply is %d bytes: %w", len(raw), ErrBadReply)
	}
	var reply ChannelReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ChannelReply{}, fmt.Errorf("%w: %w", ErrBadReply, err)
	}
	if !slices.Contains(replyStatuses, reply.Status) || !AcceptsContract(reply.Contract) {
		return ChannelReply{}, fmt.Errorf("status %q contract %d: %w", reply.Status, reply.Contract, ErrBadReply)
	}
	if len(reply.Result) == 0 {
		reply.Result = json.RawMessage("{}")
	}
	return reply, nil
}
