package ask

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var (
	errBoom  = errors.New("boom")
	fixedNow = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
)

type fakePrograms struct{ missing bool }

func (f fakePrograms) PutProgramVersion(context.Context, program.Version) error { return nil }

func (f fakePrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	if f.missing {
		return program.Version{}, program.ErrProgramNotFound
	}
	return program.Version{ID: "review-request", Version: 1}, nil
}

func (f fakePrograms) GetProgramVersion(context.Context, string, int) (program.Version, error) {
	return program.Version{}, nil
}

type fakeConfigs struct {
	stored  map[string]store.ExecutorConfig
	putErr  error
	getErr  error
	putSeen int
}

func (f *fakeConfigs) PutExecutorConfig(_ context.Context, c store.ExecutorConfig) error {
	f.putSeen++
	if f.putErr != nil {
		return f.putErr
	}
	f.stored[c.ProgramID] = c
	return nil
}

func (f *fakeConfigs) GetExecutorConfig(_ context.Context, programID, _ string) (store.ExecutorConfig, error) {
	if f.getErr != nil {
		return store.ExecutorConfig{}, f.getErr
	}
	c, ok := f.stored[programID]
	if !ok {
		return store.ExecutorConfig{}, store.ErrExecutorNotConnected
	}
	return c, nil
}

type fakeDirectory map[string]string

func (f fakeDirectory) LookupUser(_ context.Context, name string) (string, error) {
	if name == "broken" {
		return "", errBoom
	}
	if id, ok := f[name]; ok {
		return id, nil
	}
	return "", ErrUserNotFound
}

type fakeSecrets struct {
	values map[string][]byte
	err    error
}

func (f *fakeSecrets) PutSecret(_ context.Context, name string, value []byte) error {
	if f.err != nil {
		return f.err
	}
	f.values[name] = value
	return nil
}

func (f *fakeSecrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	if v, ok := f.values[name]; ok {
		return v, nil
	}
	return nil, errBoom
}

type fakeChecker struct{ emailErr, topicErr error }

func (f fakeChecker) CheckEmailIdentity(context.Context, string) error { return f.emailErr }

func (f fakeChecker) CheckTopic(context.Context, string) error { return f.topicErr }

type sent struct {
	channel, to, body string
}

type fakeSender struct {
	mu       sync.Mutex
	sent     []sent
	status   []int
	errs     []error
	attempts int
}

func (f *fakeSender) next() (int, error) {
	f.attempts++
	status, err := 200, error(nil)
	if len(f.status) > 0 {
		status, f.status = f.status[0], f.status[1:]
	}
	if len(f.errs) > 0 {
		err, f.errs = f.errs[0], f.errs[1:]
	}
	return status, err
}

func (f *fakeSender) SendEmail(_ context.Context, m EmailMessage) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.next(); err != nil {
		return "", err
	}
	f.sent = append(f.sent, sent{"email", m.To, m.Subject + "\n" + m.Body})
	return "m-1", nil
}

func (f *fakeSender) PublishSMS(_ context.Context, phone, text string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.next(); err != nil {
		return "", err
	}
	f.sent = append(f.sent, sent{"sms", phone, text})
	return "m-2", nil
}

func (f *fakeSender) PostWebhook(_ context.Context, url string, _, body []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	status, err := f.next()
	if err == nil && status < 300 {
		f.sent = append(f.sent, sent{"webhook", url, string(body)})
	}
	return status, err
}
