package grpcplugin

import (
	"strings"
	"unicode"
	"unicode/utf8"

	grpcstatus "google.golang.org/grpc/status"

	"github.com/grafana/grafana/pkg/apimachinery/errutil"
)

const maxPublicPluginMessageLen = 1024

func withPublicPluginMessage(e errutil.Error, grpcErr error) errutil.Error {
	msg := sanitizePluginMessage(grpcstatus.Convert(grpcErr).Message())
	if msg == "" {
		return e
	}

	e.PublicMessage = e.PublicMessage + ": " + msg
	return e
}

func sanitizePluginMessage(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)

	if utf8.RuneCountInString(s) > maxPublicPluginMessageLen {
		s = string([]rune(s)[:maxPublicPluginMessageLen])
	}
	return s
}
