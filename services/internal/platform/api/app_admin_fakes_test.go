package api

import (
	"context"
	"sort"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeEnables struct {
	items map[string]store.AppEnable
	err   error
}

func newFakeEnables() *fakeEnables { return &fakeEnables{items: map[string]store.AppEnable{}} }

func (f *fakeEnables) PutAppEnable(_ context.Context, e store.AppEnable) error {
	f.items[e.ProgramID+"|"+e.AppID] = e
	return f.err
}

func (f *fakeEnables) DeleteAppEnable(_ context.Context, programID, appID string) (bool, error) {
	_, ok := f.items[programID+"|"+appID]
	delete(f.items, programID+"|"+appID)
	return ok, f.err
}

func (f *fakeEnables) list(match func(e store.AppEnable) bool) ([]store.AppEnable, error) {
	keys := []string{}
	for k := range f.items {
		if match(f.items[k]) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := []store.AppEnable{}
	for _, k := range keys {
		out = append(out, f.items[k])
	}
	return out, f.err
}

func (f *fakeEnables) ListProgramApps(_ context.Context, programID string) ([]store.AppEnable, error) {
	return f.list(func(e store.AppEnable) bool { return e.ProgramID == programID })
}

func (f *fakeEnables) ListAppPrograms(_ context.Context, appID string) ([]store.AppEnable, error) {
	return f.list(func(e store.AppEnable) bool { return e.AppID == appID })
}

type fakeAudit struct {
	entries []store.AuditEntry
	err     error
}

func (f *fakeAudit) WriteAuditEntry(_ context.Context, e store.AuditEntry) error {
	f.entries = append(f.entries, e)
	return f.err
}

func (f *fakeAudit) actions() string {
	out := []string{}
	for _, e := range f.entries {
		out = append(out, e.Action+" "+e.Target)
	}
	return strings.Join(out, ", ")
}
