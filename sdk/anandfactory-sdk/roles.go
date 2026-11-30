package anandfactory

import "context"

func (c *Client) ListRoles(ctx context.Context, opts *ListOptions) ([]Role, error) {
	data, err := c.get(ctx, appendListQuery("/roles", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Role](data)
}

func (c *Client) GetRole(ctx context.Context, id string) (*Role, error) {
	data, err := c.get(ctx, "/roles/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Role](data)
}
