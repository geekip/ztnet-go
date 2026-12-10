package zerotier

import (
	"context"
	"net/http"
)

// Peers reports this daemon's own links; it is not a mesh-wide traffic probe.
func (c *Client) Peers(ctx context.Context) ([]Object, error) {
	var peers []Object
	if err := c.request(ctx, http.MethodGet, "/peer", nil, &peers); err != nil {
		return nil, err
	}
	if peers == nil {
		peers = []Object{}
	}
	return peers, nil
}

func (c *Client) ControllerStatus(ctx context.Context) (Object, error) {
	return c.object(ctx, http.MethodGet, "/controller", nil)
}
