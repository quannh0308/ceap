package ask

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	HoldAskSuffix = "-ask"
	EventOnline   = "online"
)

func NewLinkBuilder(apiURL string, key []byte, now func() time.Time) func(store.Action) (AnswerLinks, error) {
	base := strings.TrimRight(apiURL, "/")
	return func(a store.Action) (AnswerLinks, error) {
		if !strings.HasPrefix(base, "https://") {
			return AnswerLinks{}, fmt.Errorf("the API URL %q is not https", base)
		}
		token := url.QueryEscape(result.SignToken(key, a.RunID, strings.TrimSuffix(a.ActionID, HoldAskSuffix), now().Add(result.TokenTTL)))
		answer := base + "/answer?token=" + token
		return AnswerLinks{AnswerURL: answer, OptOutURL: answer + "&stop=1"}, nil
	}
}
