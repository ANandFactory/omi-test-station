package anandfactory

import "context"

func (c *Client) ListRevisions(ctx context.Context, productID string, opts *ListOptions) ([]Revision, error) {
	data, err := c.get(ctx, appendListQuery("/products/"+productID+"/revisions", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Revision](data)
}

func (c *Client) GetRevision(ctx context.Context, id string) (*Revision, error) {
	data, err := c.get(ctx, "/revisions/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Revision](data)
}

func (c *Client) CreateRevision(ctx context.Context, productID, name string) (*Revision, error) {
	data, err := c.post(ctx, "/products/"+productID+"/revisions", map[string]string{"name": name})
	if err != nil {
		return nil, err
	}
	return decode[Revision](data)
}

type RevisionUpdateParams struct {
	Name  string `json:"name,omitempty"`
	Stage string `json:"stage,omitempty"`
}

func (c *Client) UpdateRevision(ctx context.Context, id string, params RevisionUpdateParams) (*Revision, error) {
	data, err := c.put(ctx, "/revisions/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[Revision](data)
}

func (c *Client) DeleteRevision(ctx context.Context, id string) error {
	return c.del(ctx, "/revisions/"+id)
}

func (c *Client) ListRevisionPrograms(ctx context.Context, revisionID string, opts *ListOptions) ([]Program, error) {
	data, err := c.get(ctx, appendListQuery("/revisions/"+revisionID+"/programs", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[Program](data)
}

func (c *Client) AssignRevisionProgram(ctx context.Context, revisionID, programID string) error {
	_, err := c.post(ctx, "/revisions/"+revisionID+"/programs/"+programID, nil)
	return err
}

func (c *Client) UnassignRevisionProgram(ctx context.Context, revisionID, programID string) error {
	return c.del(ctx, "/revisions/"+revisionID+"/programs/"+programID)
}
