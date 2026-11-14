package anandfactory

import "context"

func (c *Client) ListPrograms(ctx context.Context, productID string) ([]Program, error) {
	data, err := c.get(ctx, "/products/"+productID+"/programs")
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
	return decode[Program](data)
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
}

func (c *Client) UpdateProgram(ctx context.Context, id string, params ProgramUpdateParams) (*Program, error) {
	data, err := c.put(ctx, "/programs/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[Program](data)
}

func (c *Client) DeleteProgram(ctx context.Context, id string) error {
	return c.del(ctx, "/programs/"+id)
}
