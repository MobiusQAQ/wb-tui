//go:build !windows

package wb

import (
	"context"
	"net"
)

func dialWBIPC(ctx context.Context, endpoint string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", endpoint)
}
