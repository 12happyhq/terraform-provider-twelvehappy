package client

import (
	"context"
	"sync"
)

// Data is what the provider block hands every resource and data source: the
// client and the organization it acts in by default ("me": the key's own).
type Data struct {
	*Client
	OrganizationID string

	floorOnce sync.Map // organization id -> *floor
}

type floor struct {
	once sync.Once
	n    int64
	err  error
}

// IntervalFloor is the shortest check interval the organization's plan allows
// (Free 300 s, Pro 30 s, Agency 15 s). Read once per run per organization.
func (d *Data) IntervalFloor(ctx context.Context, org string) (int64, error) {
	v, _ := d.floorOnce.LoadOrStore(org, &floor{})
	f := v.(*floor)
	f.once.Do(func() {
		var out struct {
			Data struct {
				Limits map[string]*int64 `json:"effective_limits"`
			} `json:"data"`
		}
		if f.err = d.Do(ctx, "GET", "/organizations/"+org+"/plan", nil, &out); f.err != nil {
			return
		}
		if p := out.Data.Limits["min_interval_seconds"]; p != nil {
			f.n = *p
		}
	})
	return f.n, f.err
}
