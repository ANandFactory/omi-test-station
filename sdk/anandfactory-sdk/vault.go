package anandfactory

import (
	"context"
	"fmt"
	"net/url"
)

// VaultDevices lists all devices in the vault.
func (c *Client) VaultDevices(ctx context.Context) ([]MediaDevice, error) {
	data, err := c.get(ctx, "/services/vault/devices")
	if err != nil {
		return nil, err
	}
	type resp struct {
		Devices []MediaDevice `json:"devices"`
	}
	r, err := decode[resp](data)
	if err != nil {
		return nil, err
	}
	return r.Devices, nil
}

// VaultEntries lists entries for a device via the vault API.
func (c *Client) VaultEntries(ctx context.Context, rootID string, afterLSN uint64, limit int, lanes string) ([]MediaEntry, error) {
	path := fmt.Sprintf("/services/vault/entries?root_id=%s", url.QueryEscape(rootID))
	if afterLSN > 0 {
		path += fmt.Sprintf("&after_lsn=%d", afterLSN)
	}
	if limit > 0 {
		path += fmt.Sprintf("&limit=%d", limit)
	}
	if lanes != "" {
		path += "&lanes=" + url.QueryEscape(lanes)
	}
	data, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	type resp struct {
		Entries []MediaEntry `json:"entries"`
	}
	r, err := decode[resp](data)
	if err != nil {
		return nil, err
	}
	return r.Entries, nil
}

// VaultSegments lists segments for a device via the vault API.
func (c *Client) VaultSegments(ctx context.Context, rootID string) ([]MediaSegment, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/vault/segments?root_id=%s", url.QueryEscape(rootID)))
	if err != nil {
		return nil, err
	}
	type resp struct {
		Segments []MediaSegment `json:"segments"`
	}
	r, err := decode[resp](data)
	if err != nil {
		return nil, err
	}
	return r.Segments, nil
}

// VaultStatus returns device status via the vault API.
func (c *Client) VaultStatus(ctx context.Context, rootID string) (*MediaStatus, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/vault/status?root_id=%s", url.QueryEscape(rootID)))
	if err != nil {
		return nil, err
	}
	return decode[MediaStatus](data)
}

// VaultHookList lists all hooks via the vault API.
func (c *Client) VaultHookList(ctx context.Context) ([]MediaHook, error) {
	data, err := c.get(ctx, "/services/vault/hooks")
	if err != nil {
		return nil, err
	}
	type resp struct {
		Hooks []MediaHook `json:"hooks"`
	}
	r, err := decode[resp](data)
	if err != nil {
		return nil, err
	}
	return r.Hooks, nil
}

// VaultHookGet returns a hook by name.
func (c *Client) VaultHookGet(ctx context.Context, name string) (*MediaHook, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/vault/hooks/%s", url.PathEscape(name)))
	if err != nil {
		return nil, err
	}
	return decode[MediaHook](data)
}

// VaultHookDelete deletes a hook by name.
func (c *Client) VaultHookDelete(ctx context.Context, name string) error {
	return c.del(ctx, fmt.Sprintf("/services/vault/hooks/%s", url.PathEscape(name)))
}

// VaultShareList lists shares for a device.
func (c *Client) VaultShareList(ctx context.Context, rootID string) ([]MediaShare, error) {
	data, err := c.get(ctx, fmt.Sprintf("/services/vault/shares?root_id=%s", url.QueryEscape(rootID)))
	if err != nil {
		return nil, err
	}
	type resp struct {
		Shares []MediaShare `json:"shares"`
	}
	r, err := decode[resp](data)
	if err != nil {
		return nil, err
	}
	return r.Shares, nil
}
