package buildedition

import "testing"

func TestFromTags(t *testing.T) {
	for _, tt := range []struct {
		tags string
		want Edition
	}{
		{tags: "", want: OSS},
		{tags: "oss,memcached", want: OSS},
		{tags: "enterprise,memcached", want: Enterprise},
		{tags: "pro,gms_pure_go", want: Pro},
		{tags: "enterprise pro", want: Pro},
	} {
		t.Run(tt.tags, func(t *testing.T) {
			if got := fromTags(tt.tags); got != tt.want {
				t.Errorf("edition = %q, want %q", got, tt.want)
			}
		})
	}
}
