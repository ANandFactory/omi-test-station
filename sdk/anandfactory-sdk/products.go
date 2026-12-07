package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
)

func (c *Client) ListProducts(ctx context.Context, opts *ListOptions) ([]Product, error) {
	data, err := c.get(ctx, appendListQuery("/products", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Product](data)
}

func (c *Client) GetProduct(ctx context.Context, id string) (*ProductDetail, error) {
	data, err := c.get(ctx, "/products/"+id)
	if err != nil {
		return nil, err
	}
	return decode[ProductDetail](data)
}

func (c *Client) CreateProduct(ctx context.Context, name string) (*Product, error) {
	data, err := c.post(ctx, "/products", map[string]string{"name": name})
	if err != nil {
		return nil, err
	}
	return decode[Product](data)
}

type ProductUpdateParams struct {
	Name               string            `json:"name,omitempty"`
	PersistentIDSource string            `json:"persistent_id_source,omitempty"`
	SerialPrefix       string            `json:"serial_prefix,omitempty"`
	ActivationMode     string            `json:"activation_mode,omitempty"`
	HardwareIDSchema   []HardwareIDField `json:"hardware_id_schema,omitempty"`
}

func (c *Client) UpdateProduct(ctx context.Context, id string, params ProductUpdateParams) (*Product, error) {
	data, err := c.put(ctx, "/products/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[Product](data)
}

func (c *Client) DeleteProduct(ctx context.Context, id string) error {
	return c.del(ctx, "/products/"+id)
}

func (c *Client) UploadProductLogo(ctx context.Context, id, filePath string) error {
	_, err := c.uploadFile(ctx, "/products/"+id+"/logo", "logo", filePath, nil)
	return err
}

func (c *Client) ListProductAccess(ctx context.Context, productID string, opts *ListOptions) ([]ProductAccess, error) {
	data, err := c.get(ctx, appendListQuery("/products/"+productID+"/access", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[ProductAccess](data)
}

func (c *Client) GrantProductAccess(ctx context.Context, productID, orgID string) error {
	_, err := c.post(ctx, "/products/"+productID+"/access", map[string]string{"org_id": orgID})
	return err
}

func (c *Client) RevokeProductAccess(ctx context.Context, productID, orgID string) error {
	return c.del(ctx, fmt.Sprintf("/products/%s/access/%s", productID, orgID))
}

func (c *Client) GetHardwareIDSchema(ctx context.Context, productID string) ([]HardwareIDField, error) {
	data, err := c.get(ctx, "/products/"+productID+"/hardware-id-schema")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Schema []HardwareIDField `json:"schema"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	return resp.Schema, nil
}
