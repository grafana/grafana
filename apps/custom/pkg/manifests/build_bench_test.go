package manifests

import (
	"fmt"
	"testing"

	customv0alpha1 "github.com/grafana/grafana/apps/custom/pkg/apis/custom/v0alpha1"
)

func BenchmarkBuild(b *testing.B) {
	for _, count := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("kinds=%d", count), func(b *testing.B) {
			apis := []customv0alpha1.CustomAPI{customAPI("default", "inventory", "Inventory")}
			kinds := make([]customv0alpha1.CustomKind, count)
			for i := range kinds {
				kinds[i] = kindDef("default", "inventory", fmt.Sprintf("Kind%d", i), fmt.Sprintf("kinds%d", i))
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, errs := Build(apis, kinds)
				if len(errs) != 0 {
					b.Fatal(errs)
				}
			}
		})
	}
}
