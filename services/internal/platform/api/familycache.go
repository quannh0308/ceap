package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// familyCache keeps each family a read request loads, so a page that names one family many times, such as Models
// with a model page per row, reads it once. Only reads carry it: a write may change the family it reads again.
type familyCache struct {
	mu  sync.Mutex
	got map[string]*familyRead
}

type familyRead struct {
	once   sync.Once
	f      home.Family
	stored business.Stored
	err    error
}

type familyCacheKey struct{}

// withFamilyCache gives every GET request its own family cache.
func withFamilyCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			r = r.WithContext(context.WithValue(r.Context(), familyCacheKey{}, &familyCache{got: map[string]*familyRead{}}))
		}
		next.ServeHTTP(w, r)
	})
}

// cachedFamily is the request's one load of a family, or a fresh load outside a read request.
func cachedFamily(ctx context.Context, id string, load func() (home.Family, business.Stored, error)) (home.Family, business.Stored, error) {
	c, ok := ctx.Value(familyCacheKey{}).(*familyCache)
	if !ok {
		return load()
	}
	c.mu.Lock()
	r, ok := c.got[id]
	if !ok {
		r = &familyRead{}
		c.got[id] = r
	}
	c.mu.Unlock()
	r.once.Do(func() { r.f, r.stored, r.err = load() })
	return r.f, r.stored, r.err
}
