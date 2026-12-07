package nosql

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
)

type fakeCollection struct {
	mu   sync.Mutex
	data map[string][]byte
	fail bool
}

func newFake() *fakeCollection { return &fakeCollection{data: map[string][]byte{}} }

func (f *fakeCollection) Put(_ context.Context, collection, id string, doc []byte) error {
	if f.fail {
		return errors.New("backend down")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[collection+"|"+id] = append([]byte(nil), doc...)
	return nil
}

func (f *fakeCollection) Get(_ context.Context, collection, id string) ([]byte, error) {
	if f.fail {
		return nil, errors.New("backend down")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[collection+"|"+id]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), v...), nil
}

func (f *fakeCollection) List(_ context.Context, collection string) ([][]byte, error) {
	if f.fail {
		return nil, errors.New("backend down")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]byte
	for k, v := range f.data {
		if len(k) > len(collection)+1 && k[:len(collection)+1] == collection+"|" {
			out = append(out, append([]byte(nil), v...))
		}
	}
	return out, nil
}

func TestNoSQLStoreNilBackendAndErrorPropagation(t *testing.T) {
	ctx := context.Background()
	st := NewStore("mongo-ish", nil) // nil backend: errors, not panics
	if _, err := st.GetSeller(ctx, "t1"); err == nil {
		t.Error("nil backend GetSeller should error")
	}
	if err := st.SaveSeller(ctx, &store.SellerConfig{TenantID: "t1"}); err == nil {
		t.Error("nil backend SaveSeller should error")
	}
	var nilStore *Store
	if _, err := nilStore.GetSeller(ctx, "t1"); err == nil {
		t.Error("nil *Store GetSeller should error")
	}
	if nilStore.DriverInfo() == "nosql:" {
		t.Error("nil DriverInfo")
	}

	fake := newFake()
	live := NewStore("fake", fake)
	if err := live.SaveSeller(ctx, nil); err == nil {
		t.Error("SaveSeller(nil) accepted")
	}
	if err := live.SaveSeller(ctx, &store.SellerConfig{TenantID: "t1"}); err != nil {
		t.Fatal(err)
	}
	// Backend outage must not masquerade as "not found" / "not seen".
	fake.fail = true
	if _, err := live.GetSeller(ctx, "t1"); err == nil {
		t.Error("backend failure masked as missing seller")
	}
	if _, err := live.GetItem(ctx, "t1", "X"); err == nil {
		t.Error("backend failure masked as ErrNotFound in GetItem")
	} else if errors.Is(err, store.ErrNotFound) {
		t.Error("GetItem mapped backend failure to ErrNotFound")
	}
	if _, err := live.HasWebhookEvent(ctx, "kra_oscu", "ev1"); err == nil {
		t.Error("backend failure masked as webhook-not-seen (replay hole)")
	}
	fake.fail = false
	if ok, err := live.HasWebhookEvent(ctx, "kra_oscu", "ev1"); err != nil || ok {
		t.Errorf("clean HasWebhookEvent: %v %v", ok, err)
	}
	if err := live.SaveWebhookEvent(ctx, &store.WebhookRecord{Provider: "kra_oscu", EventKey: "ev1"}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := live.HasWebhookEvent(ctx, "kra_oscu", "ev1"); !ok {
		t.Error("saved webhook not found")
	}
	if err := live.SaveWebhookEvent(ctx, &store.WebhookRecord{Provider: "kra_oscu", EventKey: "ev1"}); !errors.Is(err, store.ErrAlreadyExists) {
		t.Errorf("duplicate webhook: %v", err)
	}
}
