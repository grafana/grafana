package testdatasource

import (
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"
)

type recordingPacketSender struct {
	packets []*backend.StreamPacket
}

func (s *recordingPacketSender) Send(p *backend.StreamPacket) error {
	s.packets = append(s.packets, p)
	return nil
}

func TestBurstStream(t *testing.T) {
	s := ProvideService()
	for _, path := range []string{"burst-stream", "burst-stream-abc"} {
		t.Run(path, func(t *testing.T) {
			rec := &recordingPacketSender{}
			err := s.RunStream(t.Context(), &backend.RunStreamRequest{Path: path}, backend.NewStreamSender(rec))
			require.NoError(t, err, "a burst stream finishes on its own")
			require.Len(t, rec.packets, BurstStreamFrames)
		})
	}
}
