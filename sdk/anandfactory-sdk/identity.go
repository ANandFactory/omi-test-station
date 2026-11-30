package anandfactory

import "context"

func (c *Client) WhoAmI(ctx context.Context) (*Identity, error) {
	data, err := c.get(ctx, "/me")
	if err != nil {
		return nil, err
	}
	return decode[Identity](data)
}

func (c *Client) GetStats(ctx context.Context) (*Stats, error) {
	data, err := c.get(ctx, "/stats")
	if err != nil {
		return nil, err
	}
	return decode[Stats](data)
}
