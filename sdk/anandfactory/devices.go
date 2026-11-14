package anandfactory

import (
	"context"
	"encoding/json"
	"net/url"
)

func (c *Client) ListDevices(ctx context.Context, productID string) ([]Device, error) {
	path := "/devices"
	if productID != "" {
		path += "?product=" + productID
	}
	data, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	return decodeList[Device](data)
}

func (c *Client) GetDevice(ctx context.Context, id string) (*Device, error) {
	data, err := c.get(ctx, "/devices/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

// LookupDevice finds a device by persistent ID + product, serial, or activation code.
// Exactly one of the lookup params should be set.
func (c *Client) LookupDevice(ctx context.Context, opts DeviceLookupParams) (*Device, error) {
	q := url.Values{}
	if opts.PersistentID != "" {
		q.Set("persistent_id", opts.PersistentID)
	}
	if opts.ProductID != "" {
		q.Set("product_id", opts.ProductID)
	}
	if opts.Serial != "" {
		q.Set("serial", opts.Serial)
	}
	if opts.ActivationCode != "" {
		q.Set("activation_code", opts.ActivationCode)
	}
	data, err := c.get(ctx, "/devices/lookup?"+q.Encode())
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

type DeviceLookupParams struct {
	PersistentID   string
	ProductID      string
	Serial         string
	ActivationCode string
}

func (c *Client) UpdateDeviceStatus(ctx context.Context, id, status string) (*Device, error) {
	data, err := c.patch(ctx, "/devices/"+id, map[string]string{"status": status})
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

func (c *Client) ActivateDevice(ctx context.Context, serial string) (*Device, error) {
	data, err := c.post(ctx, "/devices/activate", map[string]string{"serial": serial})
	if err != nil {
		return nil, err
	}
	return decode[Device](data)
}

// ProvisionDevice provisions via the deprecated top-level endpoint.
// Prefer StationProvision for station-scoped provisioning.
func (c *Client) ProvisionDevice(ctx context.Context, params ProvisionParams) (*ProvisionResult, error) {
	data, err := c.post(ctx, "/devices/provision", params)
	if err != nil {
		return nil, err
	}
	return decode[ProvisionResult](data)
}

func (c *Client) GetHardwareIDTemplates(ctx context.Context) ([]json.RawMessage, error) {
	data, err := c.get(ctx, "/hardware-id-templates")
	if err != nil {
		return nil, err
	}
	var templates []json.RawMessage
	if err := json.Unmarshal(data, &templates); err != nil {
		return nil, err
	}
	return templates, nil
}
