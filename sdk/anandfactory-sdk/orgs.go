package anandfactory

import (
	"context"
	"encoding/json"
)

func (c *Client) ListOrgs(ctx context.Context, opts *ListOptions) ([]Org, error) {
	data, err := c.get(ctx, appendListQuery("/orgs", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Org](data)
}

func (c *Client) GetOrg(ctx context.Context, id string) (*Org, error) {
	data, err := c.get(ctx, "/orgs/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Org](data)
}

func (c *Client) CreateOrg(ctx context.Context, name string) (*Org, error) {
	data, err := c.post(ctx, "/orgs", map[string]string{"name": name})
	if err != nil {
		return nil, err
	}
	return decode[Org](data)
}

// RegenOrgToken regenerates the org's API token. Returns the new plaintext token.
func (c *Client) RegenOrgToken(ctx context.Context, orgID string) (string, error) {
	data, err := c.post(ctx, "/orgs/"+orgID+"/regen", nil)
	if err != nil {
		return "", err
	}
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return "", err
	}
	return resp.Token, nil
}

func (c *Client) UploadOrgLogo(ctx context.Context, orgID, filePath string) error {
	_, err := c.uploadFile(ctx, "/orgs/"+orgID+"/logo", "logo", filePath, nil)
	return err
}

func (c *Client) DeleteOrg(ctx context.Context, id string) error {
	return c.del(ctx, "/orgs/"+id)
}
