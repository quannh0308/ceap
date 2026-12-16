package contracttest

import (
	"context"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

type MemoryKeys struct {
	mu   sync.Mutex
	done map[string]app.ChannelReply
}

func NewMemoryKeys() *MemoryKeys { return &MemoryKeys{done: map[string]app.ChannelReply{}} }

func (m *MemoryKeys) Claim(_ context.Context, key string, _ time.Time) (appkit.KeyRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reply, ok := m.done[key]; ok {
		return appkit.KeyRecord{Status: "done", Reply: reply}, false, nil
	}
	return appkit.KeyRecord{}, true, nil
}

func (m *MemoryKeys) Finish(_ context.Context, key string, reply app.ChannelReply, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.done[key] = reply
	return nil
}

func (m *MemoryKeys) Release(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.done, key)
	return nil
}
