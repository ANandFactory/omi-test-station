package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
)

func (c *Client) ListPrograms(ctx context.Context, productID string, opts *ListOptions) ([]Program, error) {
	data, err := c.get(ctx, appendListQuery("/products/"+productID+"/programs", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Program](data)
}

func (c *Client) GetProgram(ctx context.Context, id string) (*Program, error) {
	data, err := c.get(ctx, "/programs/"+id)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Program Program `json:"program"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &envelope.Program, nil
}

type ProgramCreateParams struct {
	RevisionID string `json:"revision_id"`
	Name       string `json:"name"`
	BuildCmd   string `json:"build_cmd"`
	RepoURL    string `json:"repo_url,omitempty"`
	RepoRef    string `json:"repo_ref,omitempty"`
}

func (c *Client) CreateProgram(ctx context.Context, productID string, params ProgramCreateParams) (*Program, error) {
	data, err := c.post(ctx, "/products/"+productID+"/programs", params)
	if err != nil {
		return nil, err
	}
	return decode[Program](data)
}

type ProgramUpdateParams struct {
	Name     string `json:"name,omitempty"`
	BuildCmd string `json:"build_cmd,omitempty"`
	RepoURL  string `json:"repo_url,omitempty"`
	RepoRef  string `json:"repo_ref,omitempty"`
	IfMatch  string `json:"-"`
}

func (c *Client) UpdateProgram(ctx context.Context, id string, params ProgramUpdateParams) (*Program, error) {
	var headers map[string]string
	if params.IfMatch != "" {
		headers = map[string]string{"If-Match": params.IfMatch}
	}
	data, err := c.putWithHeaders(ctx, "/programs/"+id, params, headers)
	if err != nil {
		return nil, err
	}
	return decode[Program](data)
}

func (c *Client) DeleteProgram(ctx context.Context, id string) error {
	return c.del(ctx, "/programs/"+id)
}
