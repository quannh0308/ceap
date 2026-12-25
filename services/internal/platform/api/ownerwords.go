package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

// OwnerKeys are the JSON fields of any reply that carry words for the owner: a run's error, a block's sentence, a
// candidate's reason, a card's or a judge's words, a problem's reason. Every reply of every route passes through
// withOwnerWords, which runs the read rule (plain.Scrub) on these fields at any depth, so stored text written before a
// rule, or by a job outside CEAP's wording, never reaches the owner raw, whatever route returns it.
var OwnerKeys = map[string]bool{"reason": true, "sentence": true, "words": true, "error": true, "why": true, "message": true,
	"note": true, "failure": true, "cause": true, "detail": true}

// withOwnerWords applies the read rule to every JSON reply. A reply that is not JSON, or does not decode, goes out as
// written.
func withOwnerWords(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &ownerRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		body := rec.buf.Bytes()
		if strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			body = ownerBody(body)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(rec.status)
		_, _ = w.Write(body)
	})
}

// ownerBody is a JSON reply with the read rule run on it, or the reply as written when it does not decode.
func ownerBody(body []byte) []byte {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return body
	}
	out, err := json.Marshal(OwnerWords(doc))
	if err != nil {
		return body
	}
	return append(out, '\n')
}

// OwnerWords runs the read rule on every owner field of a decoded JSON document, at any depth.
func OwnerWords(doc any) any {
	switch v := doc.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = ownerField(k, x)
		}
	case []any:
		for i := range v {
			v[i] = OwnerWords(v[i])
		}
	}
	return doc
}

// ownerField is one field of a reply with the read rule run on it: an owner field's words, or the field's own fields.
func ownerField(key string, x any) any {
	if !OwnerKeys[key] {
		return OwnerWords(x)
	}
	switch v := x.(type) {
	case string:
		return plain.Scrub(v)
	case []any:
		for i, item := range v {
			if s, ok := item.(string); ok {
				v[i] = plain.Scrub(s)
			}
		}
	}
	return OwnerWords(x)
}

type ownerRecorder struct {
	http.ResponseWriter
	buf    bytes.Buffer
	status int
}

func (o *ownerRecorder) WriteHeader(code int)        { o.status = code }
func (o *ownerRecorder) Write(b []byte) (int, error) { return o.buf.Write(b) }
