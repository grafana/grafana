// Package correlate groups normalized alert evidence for a read-only triage agent.
package correlate

import (
	"errors"
	"sort"
	"time"
)

type Alert struct {
	Fingerprint string
	Service string
	At time.Time
}

type Group struct {
	Service string
	First time.Time
	Last time.Time
	Fingerprints []string
}

// Correlate groups events by service and a fixed window anchored at the first
// event, not a sliding chain. Input is copied; order of arrival is irrelevant.
// Callers must authenticate and partition evidence by tenant beforehand.
func Correlate(alerts []Alert, window time.Duration) ([]Group, error) {
	if window <= 0 || window > 24*time.Hour || len(alerts) > 10000 {
		return nil, errors.New("invalid correlation limits")
	}
	items := append([]Alert(nil), alerts...)
	seen := make(map[string]bool)
	for _, a := range items {
		if a.Fingerprint == "" || len(a.Fingerprint)>128 || a.Service=="" || len(a.Service)>256 || a.At.IsZero() || seen[a.Fingerprint] {
			return nil, errors.New("invalid or duplicate alert evidence")
		}
		seen[a.Fingerprint]=true
	}
	sort.Slice(items, func(i,j int) bool {
		a,b:=items[i],items[j]
		if a.Service!=b.Service { return a.Service<b.Service }
		if !a.At.Equal(b.At) { return a.At.Before(b.At) }
		return a.Fingerprint<b.Fingerprint
	})
	out:=make([]Group,0)
	for _, a:=range items {
		if len(out)==0 || out[len(out)-1].Service!=a.Service || a.At.Sub(out[len(out)-1].First)>=window {
			out=append(out,Group{Service:a.Service,First:a.At,Last:a.At})
		}
		g:=&out[len(out)-1]
		g.Last=a.At
		g.Fingerprints=append(g.Fingerprints,a.Fingerprint)
	}
	return out,nil
}
