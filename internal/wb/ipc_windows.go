//go:build windows

package wb

import (
	"context"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
)

func dialWBIPC(ctx context.Context, endpoint string) (net.Conn, error) {
	if strings.HasPrefix(endpoint, `\\`) {
		return winio.DialPipeContext(ctx, endpoint)
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", endpoint)
}
